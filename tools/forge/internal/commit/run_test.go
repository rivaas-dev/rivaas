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

package commit_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
)

var errUserAborted = errors.New("user aborted")

func TestCommitOneOfTwoModules(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	write(t, repo, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	write(t, repo, "app/main.go", "package main\n")
	write(t, repo, "keep.txt", "base\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc Field() {}\n")
	write(t, repo, "app/main.go", "package main\n\nfunc main() {}\n")
	write(t, repo, "keep.txt", "staged aside\n")
	gitCmd(t, repo, "add", "errors/errors.go", "keep.txt")

	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) {
			return []string{"errors"}, nil
		},
		Edit: func(_ *nabat.Context, _, seed string) (string, error) {
			assert.Contains(t, seed, "errors: report the field path")
			return seed, nil
		},
		Confirm: func(*nabat.Context, string) (bool, error) {
			return true, nil
		},
	}
	err := commit.Run(ctx(t), commit.AI{Provider: "cursor", Model: "auto"}, open(t, repo), fixedMessage(), ui)
	require.NoError(t, err)
	body := gitCmd(t, repo, "log", "-1", "--format=%B")
	assert.Contains(t, body, "errors: report the field path")
	status := gitCmd(t, repo, "status", "--porcelain")
	assert.Contains(t, status, "M  keep.txt")
	assert.Contains(t, status, " M app/main.go")
	assert.NotContains(t, status, "errors/errors.go")
}

func TestDeclinedConfirmCreatesNothing(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := moduleChange(t)
	before := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	ui := commit.UI{
		Select:  func(*nabat.Context, []string) ([]string, error) { return []string{"errors"}, nil },
		Edit:    func(_ *nabat.Context, _, seed string) (string, error) { return seed, nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return false, nil },
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), fixedMessage(), ui)
	require.NoError(t, err)
	after := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, before, after)
}

func TestSelectionErrorCreatesNothing(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := moduleChange(t)
	before := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) {
			return nil, errUserAborted
		},
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), fixedMessage(), ui)
	require.EqualError(t, err, errUserAborted.Error())
	after := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, before, after)
}

func TestManualMessageAfterAIFailure(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := moduleChange(t)
	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) { return []string{"errors"}, nil },
		Edit: func(_ *nabat.Context, _, seed string) (string, error) {
			assert.Equal(t, "errors: ", seed)
			return "errors: report the field path", nil
		},
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}
	gen := func(context.Context, string, string, string, string) (commit.Message, error) {
		return commit.Message{}, commit.ErrCursorNotLoggedIn
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), gen, ui)
	require.NoError(t, err)
	assert.Contains(t, gitCmd(t, repo, "log", "-1", "--format=%B"), "errors: report the field path")
}

func TestPreparedBranchSkipsChooser(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := moduleChange(t)
	gitCmd(t, repo, "checkout", "-b", "issue/1-field")
	state := filepath.Join(repo, ".git", "rivaas", "pr-state.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(state), 0o750))
	body := `{"issues":{"1":{"plans":[{"id":"p","branch":"issue/1-field","modules":["errors"]}]}}}`
	require.NoError(t, os.WriteFile(state, []byte(body), 0o600))
	selected := false
	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) {
			selected = true
			return nil, nil
		},
		Edit:    func(_ *nabat.Context, _, seed string) (string, error) { return seed, nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), fixedMessage(), ui)
	require.NoError(t, err)
	assert.False(t, selected)
	assert.Contains(t, gitCmd(t, repo, "log", "-1", "--format=%B"), "errors: report the field path")
}

func TestGitFailureStopsLaterModules(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	write(t, repo, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	write(t, repo, "app/main.go", "package main\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc A() {}\n")
	write(t, repo, "app/main.go", "package main\n\nfunc main() {}\n")
	hook := filepath.Join(repo, ".git", "hooks", "commit-msg")
	require.NoError(t, os.MkdirAll(filepath.Dir(hook), 0o750))
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	script.WriteString("if grep -q 'app:' \"$1\"; then exit 1; fi\n")
	script.WriteString("exit 0\n")
	require.NoError(t, os.WriteFile(hook, []byte(script.String()), 0o750)) //nolint:gosec // G306: executable git hook
	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) {
			return []string{"errors", "app"}, nil
		},
		Edit: func(_ *nabat.Context, _, seed string) (string, error) { return seed, nil },
		Confirm: func(*nabat.Context, string) (bool, error) {
			return true, nil
		},
	}
	gen := func(_ context.Context, _, _, _, prompt string) (commit.Message, error) {
		if strings.Contains(prompt, "SCOPE>>>\napp\n") || strings.Contains(prompt, "SCOPE>>>\napp\r") {
			return commit.Message{Subject: "add main"}, nil
		}

		return commit.Message{Subject: "report the field path"}, nil
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), gen, ui)
	var exit *commit.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 4, exit.Code)
	log := gitCmd(t, repo, "log", "--format=%s")
	assert.Contains(t, log, "errors: report the field path")
	assert.NotContains(t, log, "app: add main")
	assert.Contains(t, gitCmd(t, repo, "status", "--porcelain"), "app/main.go")
}

func TestTwoModules(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	write(t, repo, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	write(t, repo, "app/main.go", "package main\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc A() {}\n")
	write(t, repo, "app/main.go", "package main\n\nfunc main() {}\n")
	ui := commit.UI{
		Select: func(*nabat.Context, []string) ([]string, error) {
			return []string{"errors", "app"}, nil
		},
		Edit:    func(_ *nabat.Context, _, seed string) (string, error) { return seed, nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}
	n := 0
	gen := func(context.Context, string, string, string, string) (commit.Message, error) {
		n++
		if n == 1 {
			return commit.Message{Subject: "report the field path"}, nil
		}

		return commit.Message{Subject: "print the validation field path"}, nil
	}
	err := commit.Run(ctx(t), commit.AI{Model: "auto"}, open(t, repo), gen, ui)
	require.NoError(t, err)
	log := gitCmd(t, repo, "log", "--format=%s")
	assert.Contains(t, log, "errors: report the field path")
	assert.Contains(t, log, "app: print the validation field path")
}

func fixedMessage() commit.Generator {
	return func(context.Context, string, string, string, string) (commit.Message, error) {
		return commit.Message{Subject: "report the field path"}, nil
	}
}

func moduleChange(t *testing.T) string {
	t.Helper()
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc Field() {}\n")

	return repo
}

func ctx(t *testing.T) *nabat.Context {
	t.Helper()
	streams, _, _, _ := nabattest.NewTTYIO()
	app, err := nabat.New("forge", nabat.WithIO(streams))
	require.NoError(t, err)

	return nabattest.Context(t, app)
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

func open(t *testing.T, dir string) *git.Repository {
	t.Helper()
	repo, err := git.Open(t.Context(), dir)
	require.NoError(t, err)

	return repo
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
