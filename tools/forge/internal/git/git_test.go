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

package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rivaas.dev/tools/forge/internal/git"
)

func TestCommitPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		changes    []git.Change
		includeOld bool
		add        []string
		commit     []string
	}{
		{
			name: "staged deletion and in-module rename",
			changes: []git.Change{
				{XY: "D ", Path: "errors/gone.go", Kind: "deleted"},
				{XY: " M", Path: "errors/keep.go", Kind: "unstaged"},
				{XY: "R ", Path: "errors/new.go", OldPath: "errors/old.go", Kind: "renamed"},
				{XY: "??", Path: "errors/fresh.go", Kind: "untracked"},
			},
			includeOld: true,
			add:        []string{"errors/keep.go", "errors/new.go", "errors/fresh.go"},
			commit:     []string{"errors/gone.go", "errors/keep.go", "errors/old.go", "errors/new.go", "errors/fresh.go"},
		},
		{
			name: "cross-module rename omits the old path",
			changes: []git.Change{
				{XY: "R ", Path: "app/new.go", OldPath: "errors/old.go", Kind: "renamed"},
			},
			add:    []string{"app/new.go"},
			commit: []string{"app/new.go"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			add, commit := git.CommitPaths(tt.changes, func(string) bool { return tt.includeOld })
			assert.Equal(t, tt.add, add)
			assert.Equal(t, tt.commit, commit)
		})
	}
}

func TestCommitFiles_OneOfTwoModules(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/errors.go", "package errors\n")
	write(t, repo, "app/main.go", "package main\n")
	write(t, repo, "keep.txt", "staged\n")
	gitCmd(t, repo, "add", "errors/errors.go", "app/main.go", "keep.txt")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/drop.go", "package errors\n")
	gitCmd(t, repo, "add", "errors/drop.go")
	gitCmd(t, repo, "commit", "-m", "drop later")
	gitCmd(t, repo, "rm", "errors/drop.go")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc Field() {}\n")
	write(t, repo, "app/main.go", "package main\n\nfunc main() {}\n")
	write(t, repo, "keep.txt", "still staged\n")
	gitCmd(t, repo, "add", "errors/errors.go", "keep.txt")
	write(t, repo, "errors/fresh.go", "package errors\n")
	write(t, repo, "errors/a*.go", "package errors\n")

	r := open(t, repo)
	changes, err := r.Status(t.Context())
	require.NoError(t, err)
	var owned []git.Change
	for _, ch := range changes {
		if strings.HasPrefix(ch.Path, "errors/") {
			owned = append(owned, ch)
		}
	}
	add, commit := git.CommitPaths(owned, func(string) bool { return false })
	assert.NotContains(t, add, "errors/drop.go")
	assert.Contains(t, commit, "errors/drop.go")

	sha, err := r.CommitFiles(t.Context(), "errors: report the field path\n\n- name the field\n", add, commit)
	require.NoError(t, err)
	head := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "--verify", "HEAD"))
	assert.Equal(t, head, sha)
	body := gitCmd(t, repo, "log", "-1", "--format=%B")
	assert.Contains(t, body, "errors: report the field path")
	assert.Contains(t, body, "- name the field")
	names := gitCmd(t, repo, "ls-tree", "-r", "--name-only", "HEAD")
	assert.Contains(t, names, "errors/errors.go")
	assert.Contains(t, names, "errors/fresh.go")
	assert.Contains(t, names, "errors/a*.go")
	assert.NotContains(t, names, "errors/drop.go")
	status := gitCmd(t, repo, "status", "--porcelain")
	assert.Contains(t, status, "M  keep.txt")
	assert.Contains(t, status, " M app/main.go")
	assert.NotContains(t, status, "errors/")
}

func TestCommitFiles_Rename(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/old.go", "package errors\n")
	write(t, repo, "keep.txt", "stay\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	gitCmd(t, repo, "mv", "errors/old.go", "errors/new.go")
	write(t, repo, "keep.txt", "staged aside\n")
	gitCmd(t, repo, "add", "keep.txt")
	write(t, repo, "app/main.go", "package main\n")

	r := open(t, repo)
	changes, err := r.Status(t.Context())
	require.NoError(t, err)
	var rename git.Change
	for _, ch := range changes {
		if ch.Kind == "renamed" {
			rename = ch
		}
	}
	require.Equal(t, "errors/new.go", rename.Path)
	require.Equal(t, "errors/old.go", rename.OldPath)
	add, commit := git.CommitPaths([]git.Change{rename}, func(string) bool { return true })
	assert.Equal(t, []string{"errors/new.go"}, add)
	assert.Equal(t, []string{"errors/old.go", "errors/new.go"}, commit)
	_, err = r.CommitFiles(t.Context(), "errors: rename the file", add, commit)
	require.NoError(t, err)
	shown := gitCmd(t, repo, "diff-tree", "--no-commit-id", "--name-status", "-M", "-r", "HEAD")
	assert.Contains(t, shown, "R")
	assert.Contains(t, shown, "errors/old.go")
	assert.Contains(t, shown, "errors/new.go")
	status := gitCmd(t, repo, "status", "--porcelain=v1", "-uall")
	assert.Contains(t, status, "M  keep.txt")
	assert.Contains(t, status, "?? app/main.go")
}

func TestDiffUntracked_ExitOneKeepsStdout(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "README", "base\n")
	gitCmd(t, repo, "add", "README")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "errors/fresh.go", "package errors\n\nconst Hello = \"untracked contents\"\n")
	r := open(t, repo)
	text, err := r.DiffUntracked(t.Context(), "errors/fresh.go")
	require.NoError(t, err)
	assert.Contains(t, text, "untracked contents")
}

func TestPreflight(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "README", "base\n")
	gitCmd(t, repo, "add", "README")
	gitCmd(t, repo, "commit", "-m", "base")
	write(t, repo, "README", "dirty\n")
	r := open(t, repo)
	require.NoError(t, r.Preflight(t.Context()))

	gitCmd(t, repo, "checkout", "--detach")
	require.ErrorIs(t, r.Preflight(t.Context()), git.ErrNotReady)
	gitCmd(t, repo, "checkout", "main")

	gitCmd(t, repo, "checkout", "-b", "other")
	write(t, repo, "README", "other\n")
	gitCmd(t, repo, "add", "README")
	gitCmd(t, repo, "commit", "-m", "other")
	gitCmd(t, repo, "checkout", "main")
	write(t, repo, "README", "main side\n")
	gitCmd(t, repo, "add", "README")
	gitCmd(t, repo, "commit", "-m", "main side")
	merge := exec.CommandContext(t.Context(), "git", "merge", "other") //nolint:gosec // G204: fixed git binary
	merge.Dir = repo
	require.Error(t, merge.Run())
	require.ErrorIs(t, r.Preflight(t.Context()), git.ErrNotReady)
}

func TestHookAndSigning(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/errors.go", "package errors\n")
	gitCmd(t, repo, "add", "errors/errors.go")
	gitCmd(t, repo, "commit", "-m", "base")
	hookDir := filepath.Join(repo, ".git", "hooks")
	require.NoError(t, os.MkdirAll(hookDir, 0o750))
	marker := filepath.Join(repo, "hook-ran")
	hook := filepath.Join(hookDir, "commit-msg")
	script := "#!/bin/sh\ntouch " + marker + "\nexit 0\n"
	//nolint:gosec // G306: executable git hook
	require.NoError(t, os.WriteFile(hook, []byte(script), 0o750))
	write(t, repo, "errors/errors.go", "package errors\n\nfunc A() {}\n")
	r := open(t, repo)
	paths := []string{"errors/errors.go"}
	_, err := r.CommitFiles(t.Context(), "errors: add a function", paths, paths)
	require.NoError(t, err)
	_, statErr := os.Stat(marker)
	require.NoError(t, statErr)

	bad := "#!/bin/sh\nexit 1\n"
	//nolint:gosec // G306: executable git hook
	require.NoError(t, os.WriteFile(hook, []byte(bad), 0o750))
	write(t, repo, "app/main.go", "package main\n")
	write(t, repo, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	before := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	appPaths := []string{"app/main.go", "app/go.mod"}
	_, err = r.CommitFiles(t.Context(), "app: add main", appPaths, appPaths)
	require.Error(t, err)
	after := strings.TrimSpace(gitCmd(t, repo, "rev-parse", "HEAD"))
	assert.Equal(t, before, after)

	if _, lookErr := exec.LookPath("ssh-keygen"); lookErr != nil {
		t.Skip("ssh-keygen is not installed")
	}
	//nolint:gosec // G306: executable git hook
	require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o750))
	key := filepath.Join(repo, "signing")
	gitCmd(t, repo, "config", "gpg.format", "ssh")
	run(t, repo, "ssh-keygen", "-t", "ed25519", "-f", key, "-N", "", "-C", "test@example.com")
	gitCmd(t, repo, "config", "user.signingkey", key+".pub")
	gitCmd(t, repo, "config", "commit.gpgsign", "true")
	allowed := filepath.Join(repo, "allowed")
	pub, err := os.ReadFile(key + ".pub") //nolint:gosec // G304: key path is under t.TempDir
	require.NoError(t, err)
	//nolint:gosec // G703: path is under t.TempDir
	require.NoError(t, os.WriteFile(allowed, []byte("test@example.com "+string(pub)), 0o600))
	gitCmd(t, repo, "config", "gpg.ssh.allowedSignersFile", allowed)
	write(t, repo, "errors/errors.go", "package errors\n\nfunc B() {}\n")
	_, err = r.CommitFiles(t.Context(), "errors: sign the change", paths, paths)
	require.NoError(t, err)
	gitCmd(t, repo, "verify-commit", "HEAD")
}

func TestMessages_IncludesBody(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/errors.go", "package errors\n")
	gitCmd(t, repo, "add", "errors/errors.go")
	gitCmd(t, repo, "commit", "-m", "errors: add a function")
	write(t, repo, "errors/errors.go", "package errors\n\nfunc A() {}\n")
	gitCmd(t, repo, "add", "errors/errors.go")
	gitCmd(t, repo, "commit", "-m", "errors: explain the change", "-m", "- keep the old name")
	write(t, repo, "app/main.go", "package main\n")
	gitCmd(t, repo, "add", "app/main.go")
	gitCmd(t, repo, "commit", "-m", "app: leave this out")

	r := open(t, repo)
	got, err := r.Messages(t.Context(), "", "errors", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"errors: add a function",
		"errors: explain the change\n\n- keep the old name",
	}, got)
}

func TestDeleted_IncludesStagedRemoval(t *testing.T) { //nolint:paralleltest // uses t.Setenv via newRepo
	repo := newRepo(t)
	write(t, repo, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, repo, "errors/errors.go", "package errors\n")
	gitCmd(t, repo, "add", ".")
	gitCmd(t, repo, "commit", "-m", "base")
	gitCmd(t, repo, "rm", "errors/go.mod")
	deleted, err := open(t, repo).Deleted(t.Context())
	require.NoError(t, err)
	assert.Contains(t, deleted, "errors/go.mod")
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
	return run(t, dir, "git", args...)
}

func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	//nolint:gosec // G204: fixed tool name; args come from the test
	cmd := exec.CommandContext(t.Context(), name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s: %s", name, strings.Join(args, " "), out)

	return string(out)
}
