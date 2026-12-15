// Copyright 2026 The Rivaas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package commit

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rivaas.dev/tools/forge/internal/ai"
)

func TestGenerate_KeyFailureHidesDetails(t *testing.T) {
	const secret = "super-secret-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rejected "+secret, http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	_, err := Generate(t.Context(), modelConfig(srv, ai.Config{Provider: "xai", Model: "grok-4.7", APIKey: secret}), "prompt")
	require.EqualError(t, err, "the model request failed")
	assert.NotContains(t, err.Error(), secret)
}

func TestGenerate_MissingKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("Generate called the model without a key")
	}))
	t.Cleanup(srv.Close)
	t.Setenv("XAI_API_KEY", "")

	_, err := Generate(t.Context(), modelConfig(srv, ai.Config{Provider: "xai", Model: "grok-4.7"}), "prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "XAI_API_KEY")
}

func TestRedactAndCap(t *testing.T) {
	t.Parallel()
	in := "-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----\nAKIAIOSFODNN7EXAMPLE\n"
	out := Redact(in)
	assert.NotContains(t, out, "BEGIN PRIVATE KEY")
	assert.NotContains(t, out, "AKIAIOSFODNN7EXAMPLE")
	assert.Contains(t, out, "[redacted")
	long := strings.Repeat("a", diffLimit+10)
	capped := capDiff(long)
	assert.Contains(t, capped, "FORGE_DIFF_CUT bytes=")
	assert.LessOrEqual(t, strings.Index(capped, "FORGE_DIFF_CUT"), diffLimit+1)
}

func TestParseMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    Message
		wantErr bool
	}{
		{
			name: "plain json",
			raw:  `{"subject":"fix nil context in Store.Close","body":""}`,
			want: Message{Subject: "fix nil context in Store.Close"},
		},
		{
			name: "fenced json",
			raw:  "```json\n{\"subject\":\"add forge commit\",\"body\":\"- wire cursor-agent\"}\n```\n",
			want: Message{Subject: "add forge commit", Body: "- wire cursor-agent"},
		},
		{
			name: "prose then json",
			raw:  "Here you go:\n{\"subject\":\"update nix wrapper\",\"body\":\"\"}\n",
			want: Message{Subject: "update nix wrapper"},
		},
		{
			name:    "empty",
			raw:     "   ",
			wantErr: true,
		},
		{
			name:    "empty subject",
			raw:     `{"subject":"","body":"x"}`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseMessage([]byte(tt.raw))
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestGenerateSendsLowEffort(t *testing.T) {
	var effort string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var payload struct {
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		if err = json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
			return
		}
		effort = payload.Reasoning.Effort
		w.Header().Set("Content-Type", "application/json")
		if _, err = io.WriteString(w, `{"id":"resp_test","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{\"subject\":\"update forge commit flow\",\"body\":\"\"}"}]}]}`); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)

	_, err := Generate(t.Context(), modelConfig(srv, ai.Config{Provider: "xai", Model: "grok-4.7", APIKey: "k"}), "prompt")
	require.NoError(t, err)
	assert.Equal(t, "low", effort)
}

func TestGenerate_TimeoutMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(time.Second)
	}))
	t.Cleanup(srv.Close)
	prev := generateTimeout
	generateTimeout = 20 * time.Millisecond
	t.Cleanup(func() { generateTimeout = prev })

	_, err := Generate(t.Context(), modelConfig(srv, ai.Config{Provider: "xai", Model: "grok-4.7", APIKey: "k"}), "prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
	assert.NotContains(t, err.Error(), "k")
}

func modelConfig(srv *httptest.Server, cfg ai.Config) ai.Config {
	cfg.HTTP = srv.Client()
	cfg.BaseURL = srv.URL + "/v1"

	return cfg
}
