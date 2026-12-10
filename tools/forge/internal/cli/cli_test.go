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

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/release"
)

func TestCommitNeedsTerminal(t *testing.T) { //nolint:paralleltest // mutates execute and uses t.Setenv
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc Field() {}\n")
	before := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))

	called := false
	prev := execute
	execute = func(*nabat.Context, ai.Config) error {
		called = true
		return nil
	}
	t.Cleanup(func() { execute = prev })

	streams, _, _, errOut := nabattest.NewIO()
	app := newApp(t, streams)
	env := map[string]string{
		"RIVAAS_NONINTERACTIVE": "1",
		"RIVAAS_MODULES":        "errors",
		"RIVAAS_MESSAGE":        "errors: update",
		"RIVAAS_CONFIRM":        "1",
	}
	got := nabattest.Capture(t, app, []string{"commit"}, nabattest.WithDir(repo), nabattest.WithEnvVars(env))
	var exit *commit.ExitError
	require.ErrorAs(t, got.Err, &exit)
	assert.Equal(t, 2, exit.Code)
	assert.Contains(t, errOut.String(), "forge commit needs a terminal")
	assert.False(t, called)
	after := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, before, after)
}

func TestReleaseNeedsTerminal(t *testing.T) {
	t.Parallel()
	streams, _, _, errOut := nabattest.NewIO()
	app := newApp(t, streams)
	err := nabattest.Run(t, app, []string{"release"})
	var exit *release.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 2, exit.Code)
	assert.Contains(t, errOut.String(), "forge release needs a terminal")
}

func TestRemovedFlagsAreUnknown(t *testing.T) {
	t.Parallel()
	tests := []string{"--noninteractive", "--modules", "--message", "--yes", "-y"}
	for _, flag := range tests {
		t.Run(flag, func(t *testing.T) {
			t.Parallel()
			streams, _, _, _ := nabattest.NewIO()
			app := newApp(t, streams)
			err := nabattest.Run(t, app, []string{"commit", flag})
			require.Error(t, err)
			assert.Contains(t, strings.ToLower(err.Error()), "unknown")
		})
	}
}

func TestHelpAndVersionWithoutTerminal(t *testing.T) {
	t.Parallel()
	streams, _, _, _ := nabattest.NewIO()
	app := newApp(t, streams)
	help := nabattest.Capture(t, app, []string{"--help"})
	require.NoError(t, help.Err)
	text := help.Stdout.String() + help.Stderr.String()
	assert.Contains(t, text, "commit")
	assert.Contains(t, text, "release")

	streams, _, out, _ := nabattest.NewIO()
	app = newApp(t, streams)
	ver := nabattest.Capture(t, app, []string{"--version"})
	require.NoError(t, ver.Err)
	assert.Contains(t, out.String()+ver.Stderr.String()+ver.Stdout.String(), "0.0.0")

	streams, _, _, _ = nabattest.NewIO()
	app = newApp(t, streams)
	usage := nabattest.Capture(t, app, []string{"commit", "--help"})
	require.NoError(t, usage.Err)
	helpText := usage.Stdout.String() + usage.Stderr.String()
	assert.Contains(t, helpText, "--ai-provider")
	assert.Contains(t, helpText, "--ai-model")
	assert.Contains(t, helpText, "--ai-api-key")
	assert.NotContains(t, helpText, "--noninteractive")
	assert.NotContains(t, helpText, "--modules")
	assert.NotContains(t, helpText, "--message")
	assert.NotContains(t, helpText, "--yes")
}

func TestAIBinding(t *testing.T) { //nolint:paralleltest // mutates execute; WithEnvVars forbids Parallel
	var got ai.Config
	prev := execute
	execute = func(_ *nabat.Context, cfg ai.Config) error {
		got = cfg
		return nil
	}
	t.Cleanup(func() { execute = prev })

	tests := []struct {
		name string
		args []string
		env  map[string]string
		want ai.Config
	}{
		{
			name: "defaults",
			args: []string{"commit"},
			want: ai.Config{Provider: "xai", Model: "grok-4.7"},
		},
		{
			name: "flag beats the environment",
			args: []string{"commit", "--ai-model", "gpt-5"},
			env:  map[string]string{"RIVAAS_FORGE_AI_MODEL": "auto"},
			want: ai.Config{Provider: "xai", Model: "gpt-5", ExplicitModel: true},
		},
		{
			name: "environment model",
			args: []string{"commit"},
			env:  map[string]string{"RIVAAS_FORGE_AI_MODEL": "gpt-5"},
			want: ai.Config{Provider: "xai", Model: "gpt-5", ExplicitModel: true},
		},
	}
	for _, tt := range tests { //nolint:paralleltest // shares execute and uses WithEnvVars
		t.Run(tt.name, func(t *testing.T) {
			got = ai.Config{}
			streams, _, _, _ := nabattest.NewTTYIO()
			app := newApp(t, streams)
			require.NoError(t, nabattest.Run(t, app, tt.args, nabattest.WithEnvVars(tt.env)))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAIBinding_UnknownProvider(t *testing.T) { //nolint:paralleltest // mutates execute
	called := false
	prev := execute
	execute = func(*nabat.Context, ai.Config) error {
		called = true
		return nil
	}
	t.Cleanup(func() { execute = prev })

	streams, _, _, _ := nabattest.NewIO()
	app := newApp(t, streams)
	err := nabattest.Run(t, app, []string{"commit", "--ai-provider", "nope"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must be one of")
	assert.False(t, called)
	assert.NotContains(t, err.Error(), "nope is valid")
}

func TestAPIKeyNotPrinted(t *testing.T) {
	t.Parallel()
	const secret = "super-secret-key"
	streams, _, _, errOut := nabattest.NewIO()
	app := newApp(t, streams)
	got := nabattest.Capture(t, app, []string{"commit", "--ai-api-key", secret})
	require.Error(t, got.Err)
	assert.NotContains(t, errOut.String(), secret)
	assert.NotContains(t, got.Err.Error(), secret)
}

func newApp(t *testing.T, streams *nabat.IOStreams) *nabat.App {
	t.Helper()
	return New(streams)
}

func newRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-b", "main")
	gitCmd(t, dir, "config", "user.email", "test@example.com")
	gitCmd(t, dir, "config", "user.name", "Test")

	return dir
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func gitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	//nolint:gosec // G204: fixed git binary; args come from the test
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %s: %s", strings.Join(args, " "), out)

	return string(out)
}
