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

	"rivaas.dev/tools/forge/internal/ai"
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
			assert.Contains(t, seed, "errors: add the field path")
			return seed, nil
		},
		Confirm: func(*nabat.Context, string) (bool, error) {
			return true, nil
		},
	}
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), fixedMessage(), ui)
	require.NoError(t, err)
	body := gitCmd(t, repo, "log", "-1", "--format=%B")
	assert.Contains(t, body, "errors: add the field path")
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
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), fixedMessage(), ui)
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
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), fixedMessage(), ui)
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
			return "errors: add the field path", nil
		},
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}
	gen := func(context.Context, string) (commit.Message, error) {
		return commit.Message{}, errors.New("the model request failed")
	}
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), gen, ui)
	require.NoError(t, err)
	assert.Contains(t, gitCmd(t, repo, "log", "-1", "--format=%B"), "errors: add the field path")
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
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), fixedMessage(), ui)
	require.NoError(t, err)
	assert.False(t, selected)
	assert.Contains(t, gitCmd(t, repo, "log", "-1", "--format=%B"), "errors: add the field path")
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
	gen := func(_ context.Context, prompt string) (commit.Message, error) {
		if strings.Contains(prompt, "SCOPE>>>\napp\n") || strings.Contains(prompt, "SCOPE>>>\napp\r") {
			return commit.Message{Subject: "add main"}, nil
		}

		return commit.Message{Subject: "add the field path"}, nil
	}
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), gen, ui)
	var exit *commit.ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 4, exit.Code)
	log := gitCmd(t, repo, "log", "--format=%s")
	assert.Contains(t, log, "errors: add the field path")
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
	gen := func(context.Context, string) (commit.Message, error) {
		n++
		if n == 1 {
			return commit.Message{Subject: "add the field path"}, nil
		}

		return commit.Message{Subject: "add the validation field path"}, nil
	}
	err := commit.Run(ctx(t), ai.Config{}, open(t, repo), gen, ui)
	require.NoError(t, err)
	log := gitCmd(t, repo, "log", "--format=%s")
	assert.Contains(t, log, "errors: add the field path")
	assert.Contains(t, log, "app: add the validation field path")
}

func TestAcceptEditorAndCancel(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("editor failed")
	confirmCalled := false
	ui := commit.UI{
		Edit: func(*nabat.Context, string, string) (string, error) { return "", sentinel },
		Confirm: func(*nabat.Context, string) (bool, error) {
			confirmCalled = true
			return true, nil
		},
	}
	_, _, err := acceptOn(t, context.Background(), ui, func(context.Context, string) (commit.Message, error) {
		return commit.Message{}, errors.New("model down")
	})
	require.ErrorIs(t, err, sentinel)
	assert.False(t, confirmCalled)

	edits := 0
	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		edits++
		if edits == 1 {
			return "nope", nil
		}
		return "", sentinel
	}
	_, _, err = acceptOn(t, context.Background(), ui, fixedMessage())
	require.ErrorIs(t, err, sentinel)
	assert.Equal(t, 2, edits)
	assert.False(t, confirmCalled)

	ctx, cancel := context.WithCancel(context.Background())
	edits = 0
	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		edits++
		cancel()
		return "nope", nil
	}
	_, _, err = acceptOn(t, ctx, ui, fixedMessage())
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, edits)

	edits = 0
	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		edits++
		return "nope", nil
	}
	text, ok, err := acceptOn(t, context.Background(), ui, fixedMessage())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, text)
	assert.Equal(t, 2, edits)

	ctx, cancel = context.WithCancel(context.Background())
	edits = 0
	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		edits++
		if edits == 2 {
			cancel()
		}
		return "nope", nil
	}
	_, _, err = acceptOn(t, ctx, ui, fixedMessage())
	require.ErrorIs(t, err, context.Canceled)
	assert.NotEqual(t, "", err)

	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		return "  app: update dependencies\n", nil
	}
	ui.Confirm = func(*nabat.Context, string) (bool, error) { return true, nil }
	text, ok, err = acceptOn(t, context.Background(), ui, fixedMessage())
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "app: update dependencies", text)

	ui.Confirm = func(*nabat.Context, string) (bool, error) { return false, nil }
	text, ok, err = acceptOn(t, context.Background(), ui, fixedMessage())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, text)

	ui.Confirm = func(*nabat.Context, string) (bool, error) { return false, sentinel }
	_, _, err = acceptOn(t, context.Background(), ui, fixedMessage())
	require.ErrorIs(t, err, sentinel)

	ctx, cancel = context.WithCancel(context.Background())
	ui.Confirm = func(*nabat.Context, string) (bool, error) {
		cancel()
		return false, nil
	}
	text, ok, err = acceptOn(t, ctx, ui, fixedMessage())
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ok)
	assert.Empty(t, text)

	canceled, stop := context.WithCancel(context.Background())
	stop()
	edits = 0
	ui.Edit = func(*nabat.Context, string, string) (string, error) {
		edits++
		return "app: update dependencies", nil
	}
	_, _, err = acceptOn(t, canceled, ui, fixedMessage())
	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, edits)

	deadline, stopDeadline := context.WithTimeout(context.Background(), 0)
	defer stopDeadline()
	<-deadline.Done()
	_, _, err = acceptOn(t, deadline, ui, fixedMessage())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Zero(t, edits)
}

func TestAcceptReachesEditorAfterDraftFailure(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		gen  commit.Generator
	}{
		{"model error", func(context.Context, string) (commit.Message, error) {
			return commit.Message{}, errors.New("model down")
		}},
		{"invalid subject", func(context.Context, string) (commit.Message, error) {
			return commit.Message{Subject: "Subject"}, nil
		}},
		{"generator deadline", func(context.Context, string) (commit.Message, error) {
			return commit.Message{}, context.DeadlineExceeded
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			edited := false
			ui := commit.UI{Edit: func(*nabat.Context, string, string) (string, error) {
				edited = true
				return "", errors.New("stop")
			}}
			_, _, err := acceptOn(t, context.Background(), ui, tc.gen)
			require.Error(t, err)
			assert.True(t, edited)
		})
	}
}

func acceptOn(t *testing.T, ctx context.Context, ui commit.UI, gen commit.Generator) (string, bool, error) {
	t.Helper()
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app, nabattest.WithContext(ctx))
	return commit.Accept(c, ui, "app", "prompt", gen, 1)
}

func fixedMessage() commit.Generator {
	return func(context.Context, string) (commit.Message, error) {
		return commit.Message{Subject: "add the field path"}, nil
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
