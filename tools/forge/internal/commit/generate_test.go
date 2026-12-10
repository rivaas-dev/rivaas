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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerate_KeyStaysOutOfArgv(t *testing.T) { //nolint:paralleltest // mutates cursorBin
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	keyFile := filepath.Join(dir, "key")
	script := filepath.Join(dir, "cursor-agent")
	body := "#!/bin/sh\n" +
		"if [ \"$1\" = status ]; then echo logged in; exit 0; fi\n" +
		"printf '%s\\n' \"$@\" > " + argsFile + "\n" +
		"if [ -n \"$CURSOR_API_KEY\" ]; then echo present > " + keyFile + "; fi\n" +
		"printf '%s\\n' '{\"subject\":\"fix nil context in Store.Close\",\"body\":\"\"}'\n"
	require.NoError(t, os.WriteFile(script, []byte(body), 0o750)) //nolint:gosec // G306: executable fake cursor-agent
	prev := cursorBin
	cursorBin = script
	t.Cleanup(func() { cursorBin = prev })

	const secret = "super-secret-key"
	msg, err := Generate(t.Context(), dir, "auto", secret, "prompt")
	require.NoError(t, err)
	assert.Equal(t, "fix nil context in Store.Close", msg.Subject)
	args, err := os.ReadFile(argsFile) //nolint:gosec // G304: path is under t.TempDir
	require.NoError(t, err)
	assert.NotContains(t, string(args), secret)
	assert.Contains(t, string(args), "--model")
	assert.Contains(t, string(args), "auto")
	key, err := os.ReadFile(keyFile) //nolint:gosec // G304: path is under t.TempDir
	require.NoError(t, err)
	assert.Equal(t, "present\n", string(key))
}

func TestGenerate_KeyFailureHidesStderr(t *testing.T) { //nolint:paralleltest // mutates cursorBin
	dir := t.TempDir()
	script := filepath.Join(dir, "cursor-agent")
	const secret = "super-secret-key"
	body := "#!/bin/sh\necho " + secret + " >&2\nexit 1\n"
	require.NoError(t, os.WriteFile(script, []byte(body), 0o750)) //nolint:gosec // G306: executable fake cursor-agent
	prev := cursorBin
	cursorBin = script
	t.Cleanup(func() { cursorBin = prev })

	_, err := Generate(t.Context(), dir, "auto", secret, "prompt")
	require.EqualError(t, err, "cursor-agent failed")
	assert.NotContains(t, err.Error(), secret)
}

func TestGenerate_NotLoggedIn(t *testing.T) { //nolint:paralleltest // mutates cursorBin
	dir := t.TempDir()
	script := filepath.Join(dir, "cursor-agent")
	body := "#!/bin/sh\nif [ \"$1\" = status ]; then echo 'Not logged in'; exit 1; fi\nexit 1\n"
	require.NoError(t, os.WriteFile(script, []byte(body), 0o750)) //nolint:gosec // G306: executable fake cursor-agent
	prev := cursorBin
	cursorBin = script
	t.Cleanup(func() { cursorBin = prev })

	_, err := Generate(t.Context(), dir, "auto", "", "prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not logged in")
}

func TestRedactAndCap(t *testing.T) {
	t.Parallel()
	in := "-----BEGIN PRIVATE KEY-----\nsecret\n-----END PRIVATE KEY-----\nAKIAIOSFODNN7EXAMPLE\n"
	out := redact(in)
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

func TestGenerate_TimeoutMessage(t *testing.T) { //nolint:paralleltest // mutates cursorBin
	dir := t.TempDir()
	script := filepath.Join(dir, "cursor-agent")
	body := "#!/bin/sh\nif [ \"$1\" = status ]; then echo logged in; exit 0; fi\nsleep 5\n"
	require.NoError(t, os.WriteFile(script, []byte(body), 0o750)) //nolint:gosec // G306: executable fake cursor-agent
	prevBin := cursorBin
	prevTimeout := cursorTimeout
	cursorBin = script
	cursorTimeout = 50 * time.Millisecond
	t.Cleanup(func() {
		cursorBin = prevBin
		cursorTimeout = prevTimeout
	})

	_, err := Generate(t.Context(), dir, "auto", "", "prompt")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
}
