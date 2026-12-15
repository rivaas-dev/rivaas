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

//nolint:gosec // G204: the test runs git in a temporary repository.
package commit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/discover"
	"rivaas.dev/tools/forge/internal/git"
)

func TestEditMessageCancelAndSkip(t *testing.T) {
	t.Parallel()
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	text, ok, err := editMessage(c, UI{Edit: func(*nabat.Context, string, string) (string, error) {
		return "  app: update dependencies\n", nil
	}}, "app", "app: ", 1)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "app: update dependencies", text)

	sentinel := errors.New("editor failed")
	_, _, err = editMessage(c, UI{Edit: func(*nabat.Context, string, string) (string, error) {
		return "", sentinel
	}}, "app", "app: ", 1)
	require.ErrorIs(t, err, sentinel)
}

func TestCommitOneEditorAndCancel(t *testing.T) {
	repoDir := internalRepo(t)
	writeInternal(t, repoDir, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	writeInternal(t, repoDir, "app/main.go", "package main\n")
	gitInternal(t, repoDir, "add", ".")
	gitInternal(t, repoDir, "commit", "-m", "base")
	writeInternal(t, repoDir, "app/main.go", "package main\n\nfunc main() {}\n")
	repo, err := git.Open(context.Background(), repoDir)
	require.NoError(t, err)
	changes, err := repo.Status(context.Background())
	require.NoError(t, err)
	before := gitInternal(t, repoDir, "rev-parse", "HEAD")

	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	sentinel := errors.New("editor failed")
	ok, err := commitOne(moduleCommit{
		c: c, repo: repo, ui: UI{
			Edit:    func(*nabat.Context, string, string) (string, error) { return "", sentinel },
			Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
		},
		gen:     func(context.Context, string) (Message, error) { return Message{Subject: "update dependencies"}, nil },
		sum:     discover.Summary{Name: "app", Changes: changes},
		index:   1,
		total:   1,
		modules: []string{"app"},
	})
	require.ErrorIs(t, err, sentinel)
	assert.False(t, ok)
	assert.Equal(t, before, gitInternal(t, repoDir, "rev-parse", "HEAD"))

	ctx, cancel := context.WithCancel(context.Background())
	c.SetContext(ctx)
	ok, err = commitOne(moduleCommit{
		c: c, repo: repo, ui: UI{
			Edit: func(*nabat.Context, string, string) (string, error) { return "app: update dependencies", nil },
			Confirm: func(*nabat.Context, string) (bool, error) {
				cancel()
				return false, nil
			},
		},
		gen:     func(context.Context, string) (Message, error) { return Message{Subject: "update dependencies"}, nil },
		sum:     discover.Summary{Name: "app", Changes: changes},
		index:   1,
		total:   1,
		modules: []string{"app"},
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ok)
	assert.Equal(t, before, gitInternal(t, repoDir, "rev-parse", "HEAD"))

	c.SetContext(context.Background())
	ok, err = commitOne(moduleCommit{
		c: c, repo: repo, ui: UI{
			Edit:    func(*nabat.Context, string, string) (string, error) { return "app: update dependencies", nil },
			Confirm: func(*nabat.Context, string) (bool, error) { return false, nil },
		},
		gen:     func(context.Context, string) (Message, error) { return Message{Subject: "update dependencies"}, nil },
		sum:     discover.Summary{Name: "app", Changes: changes},
		index:   1,
		total:   1,
		modules: []string{"app"},
	})
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, before, gitInternal(t, repoDir, "rev-parse", "HEAD"))
}

func internalRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitInternal(t, dir, "init", "-b", "main")
	gitInternal(t, dir, "config", "user.email", "test@example.com")
	gitInternal(t, dir, "config", "user.name", "Test")
	return dir
}

func writeInternal(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func gitInternal(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return string(out)
}
