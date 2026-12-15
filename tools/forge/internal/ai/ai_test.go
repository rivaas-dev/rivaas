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

package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelDefaults(t *testing.T) {
	t.Parallel()
	got, err := Model(Config{Provider: "xai"})
	require.NoError(t, err)
	assert.Equal(t, "grok-4.7", got.Model)

	got, err = Model(Config{Provider: "openai", Model: "gpt-5", ExplicitModel: true})
	require.NoError(t, err)
	assert.Equal(t, "gpt-5", got.Model)

	for provider, model := range defaultModels {
		got, err = Model(Config{Provider: provider})
		require.NoError(t, err)
		assert.Equal(t, model, got.Model)
	}
}

func TestModelRejectsAuto(t *testing.T) {
	t.Parallel()
	_, err := Model(Config{Provider: "xai", Model: "auto", ExplicitModel: true})
	require.EqualError(t, err, "the model name auto is not supported")
}

func TestGenerateMissingKeyDoesNotCallHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("Generate made an HTTP request without a key")
	}))
	t.Cleanup(srv.Close)
	for _, name := range []string{
		"XAI_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY",
	} {
		t.Setenv(name, "")
	}

	_, err := Generate(t.Context(), testConfig(srv, Config{Provider: "xai", Model: "grok-4.7"}), "prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--ai-api-key")
	assert.Contains(t, err.Error(), "RIVAAS_FORGE_AI_API_KEY")
	assert.Contains(t, err.Error(), "XAI_API_KEY")
}

func TestXAIResponsesEndpoint(t *testing.T) {
	const secret = "super-secret-key"
	var path, model string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var payload struct {
			Model     string `json:"model"`
			Reasoning struct {
				Effort string `json:"effort"`
			} `json:"reasoning"`
		}
		if err = json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
			return
		}
		model = payload.Model
		if payload.Reasoning.Effort != "" {
			t.Errorf("effort = %q, want the model default", payload.Reasoning.Effort)
		}
		if path != "/v1/responses" {
			http.Error(w, "wrong path "+path, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, writeErr := io.WriteString(w, responsesBody); writeErr != nil {
			http.Error(w, writeErr.Error(), http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)

	text, err := Generate(t.Context(), testConfig(srv, Config{
		Provider: "xai",
		Model:    "grok-4.7",
		APIKey:   secret,
	}), "prompt")
	require.NoError(t, err)
	assert.Equal(t, "/v1/responses", path)
	assert.Equal(t, "grok-4.7", model)
	assert.Contains(t, text, "fix nil context")
	assert.NotContains(t, text, secret)
}

func TestOpenAIChatModelOmitsEffort(t *testing.T) {
	var sawEffort bool
	var called bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var payload struct {
			Reasoning json.RawMessage `json:"reasoning"`
		}
		if err = json.Unmarshal(body, &payload); err != nil {
			t.Error(err)
			return
		}
		if len(payload.Reasoning) > 0 && string(payload.Reasoning) != "null" {
			sawEffort = true
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err = io.WriteString(w, responsesBody); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)

	_, err := Generate(t.Context(), testConfig(srv, Config{
		Provider: "openai",
		Model:    "gpt-4",
		APIKey:   "k",
		Effort:   EffortLow,
	}), "prompt")
	require.NoError(t, err)
	assert.True(t, called)
	assert.False(t, sawEffort)
}

func TestGenerateScrubsKey(t *testing.T) {
	const secret = "super-secret-key"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rejected "+secret, http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	_, err := Generate(t.Context(), testConfig(srv, Config{
		Provider: "xai",
		Model:    "grok-4.7",
		APIKey:   secret,
	}), "prompt")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.Contains(t, err.Error(), "[redacted]")
}

func testConfig(srv *httptest.Server, cfg Config) Config {
	cfg.HTTP = srv.Client()
	cfg.BaseURL = srv.URL + "/v1"

	return cfg
}

const responsesBody = `{
  "id": "resp_test",
  "object": "response",
  "status": "completed",
  "model": "grok-4.7",
  "output": [
    {
      "type": "message",
      "id": "msg_test",
      "status": "completed",
      "role": "assistant",
      "content": [
        {
          "type": "output_text",
          "text": "{\"subject\":\"fix nil context in Store.Close\",\"body\":\"\"}",
          "annotations": []
        }
      ]
    }
  ]
}
`
