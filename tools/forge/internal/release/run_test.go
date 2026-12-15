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

package release

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
)

func TestRecheckCleanAndDirty(t *testing.T) {
	root, repo, head := syncedRepo(t)
	plan := Plan{Remote: "origin", Branch: "main", Head: head}
	require.NoError(t, recheck(context.Background(), repo, plan))

	writeFile(t, filepath.Join(root, "dirty.txt"), "x")
	err := recheck(context.Background(), repo, plan)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the work tree has uncommitted changes. nothing was tagged.")
	assert.NotContains(t, err.Error(), "nothing was fetched")

	gitAdd(t, root, "add", "dirty.txt")
	gitAdd(t, root, "commit", "-m", "dirty")
	err = recheck(context.Background(), repo, plan)
	require.Error(t, err)
	assert.Contains(t, err.Error(), head)
	assert.Contains(t, err.Error(), "nothing was tagged.")
}

func TestTypedConfirmNonInteractive(t *testing.T) {
	t.Parallel()
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	ok, err := typedConfirm(c)
	assert.False(t, ok)
	var confirm *nabat.ConfirmationError
	require.ErrorAs(t, err, &confirm)
	assert.ErrorIs(t, err, nabat.ErrConfirmationRequired)
}

func TestReviewAndPublishApproval(t *testing.T) {
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	// An empty GH_TOKEN is ignored. go-gh then runs `gh auth token`.
	t.Setenv("GH_PATH", filepath.Join(t.TempDir(), "gh"))
	root, repo, head := syncedRepo(t)
	state, err := repo.ReleaseState(context.Background())
	require.NoError(t, err)
	view := reviewData{Plan: Plan{Remote: "origin", Branch: "main", Head: head, ProjectTag: "release-2026.12.14", ProjectName: "Rivaas 2026.12.14"}}

	err = runApproval(t, repo, state, view, "Cancel release", func(*nabat.Context) (bool, error) {
		t.Fatal("confirm")
		return false, nil
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "release was not confirmed. nothing was tagged.")
	assert.False(t, errors.Is(err, context.Canceled))
	assert.False(t, Exists(state))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = runApprovalContext(t, ctx, repo, state, view, "Continue to confirmation", func(*nabat.Context) (bool, error) {
		return false, nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.NotContains(t, err.Error(), "release was not confirmed")
	assert.False(t, Exists(state))

	err = runApproval(t, repo, state, view, "Continue to confirmation", func(*nabat.Context) (bool, error) {
		return true, nil
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no GitHub token")
	assert.False(t, Exists(state))

	writeFile(t, filepath.Join(root, "later.txt"), "x")
	err = runApproval(t, repo, state, view, "Continue to confirmation", func(*nabat.Context) (bool, error) {
		return true, nil
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "uncommitted changes. nothing was tagged.")
	assert.False(t, Exists(state))
	require.NoError(t, os.Remove(filepath.Join(root, "later.txt")))
}

func TestReviewAndPublishCancelBeforeCheckpoint(t *testing.T) {
	_, repo, head := syncedRepo(t)
	state, err := repo.ReleaseState(context.Background())
	require.NoError(t, err)
	view := reviewData{Plan: Plan{
		Remote: "origin", Branch: "main", Head: head,
		ProjectTag: "release-2026.12.14", ProjectName: "Rivaas 2026.12.14",
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	prev := lookupToken
	lookupToken = func() (string, error) {
		cancel()
		return "dummy", nil
	}
	t.Cleanup(func() { lookupToken = prev })
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app, nabattest.WithContext(ctx))
	err = reviewAndPublish(c, repo, state, view, func(*nabat.Context, string, []string, string) (string, error) { //nolint:contextcheck // ctx is set on c above
		return "Continue to confirmation", nil
	}, func(*nabat.Context) (bool, error) {
		return true, nil
	}, nil, commit.UI{}, func(context.Context, string, string, string, string, string) (string, error) {
		t.Fatal("draft")
		return "", nil
	}, func(string) error {
		t.Fatal("remove")
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	var exit *ExitError
	assert.False(t, errors.As(err, &exit))
	assert.NotContains(t, err.Error(), "release was not confirmed")
	assert.False(t, Exists(state))
}

func runApproval(t *testing.T, repo *git.Repository, state string, view reviewData, choice string, confirm func(*nabat.Context) (bool, error)) error {
	t.Helper()
	return runApprovalContext(t, context.Background(), repo, state, view, choice, confirm)
}

func runApprovalContext(t *testing.T, ctx context.Context, repo *git.Repository, state string, view reviewData, choice string, confirm func(*nabat.Context) (bool, error)) error {
	t.Helper()
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app, nabattest.WithContext(ctx))
	// The nabat context carries ctx. reviewAndPublish reads it from c.
	return reviewAndPublish(c, repo, state, view, func(*nabat.Context, string, []string, string) (string, error) { //nolint:contextcheck // ctx is set on c above
		return choice, nil
	}, confirm, nil, commit.UI{}, func(context.Context, string, string, string, string, string) (string, error) {
		t.Fatal("draft")
		return "", nil
	}, Remove)
}

func TestReviewAndPublishCanceledBeforeReview(t *testing.T) {
	_, repo, head := syncedRepo(t)
	state, err := repo.ReleaseState(context.Background())
	require.NoError(t, err)
	view := reviewData{Plan: Plan{
		Remote: "origin", Branch: "main", Head: head,
		ProjectTag: "release-2026.12.14", ProjectName: "Rivaas 2026.12.14",
	}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app, nabattest.WithContext(ctx))
	err = reviewAndPublish(c, repo, state, view, func(*nabat.Context, string, []string, string) (string, error) {
		t.Fatal("menu")
		return "", nil
	}, func(*nabat.Context) (bool, error) {
		t.Fatal("confirm")
		return false, nil
	}, nil, commit.UI{}, func(context.Context, string, string, string, string, string) (string, error) {
		t.Fatal("draft")
		return "", nil
	}, func(string) error {
		t.Fatal("remove")
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, Exists(state))
}

func TestReviewRejectsRemoteChangedAfterConfirm(t *testing.T) {
	t.Setenv("GH_TOKEN", "dummy")
	t.Setenv("GITHUB_TOKEN", "dummy")
	t.Setenv("GH_PATH", filepath.Join(t.TempDir(), "gh"))
	root, repo, head := syncedRepo(t)
	state, err := repo.ReleaseState(context.Background())
	require.NoError(t, err)
	view := reviewData{Plan: Plan{
		Remote: "origin", Branch: "main", Head: head,
		ProjectTag: "release-2026.12.14", ProjectName: "Rivaas 2026.12.14",
	}}
	var after string
	prev := lookupToken
	lookupToken = func() (string, error) {
		gitAdd(t, root, "remote", "set-url", "origin", "git@github.com:rivaas-dev/rivaas.git")
		gitAdd(t, root, "remote", "set-url", "--push", "origin", "git@github.com:fork/rivaas.git")
		var remErr error
		after, remErr = repo.Remotes(context.Background())
		require.NoError(t, remErr)
		return "dummy", nil
	}
	t.Cleanup(func() { lookupToken = prev })
	streams, _, _, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	err = reviewAndPublish(c, repo, state, view, func(*nabat.Context, string, []string, string) (string, error) {
		return "Continue to confirmation", nil
	}, func(*nabat.Context) (bool, error) {
		return true, nil
	}, nil, commit.UI{}, func(context.Context, string, string, string, string, string) (string, error) {
		t.Fatal("draft")
		return "", nil
	}, func(string) error {
		t.Fatal("remove")
		return nil
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "origin is not an ssh remote")
	assert.False(t, Exists(state))
	text, textErr := repo.Remotes(context.Background())
	require.NoError(t, textErr)
	assert.Equal(t, after, text)
	assert.Contains(t, text, "git@github.com:rivaas-dev/rivaas.git")
	assert.Contains(t, text, "git@github.com:fork/rivaas.git")
}

func syncedRepo(t *testing.T) (string, *git.Repository, string) {
	t.Helper()
	root := gitRepo(t)
	bare := t.TempDir()
	gitAdd(t, bare, "init", "--bare", "-b", "main")
	gitAdd(t, root, "remote", "add", "origin", bare)
	gitAdd(t, root, "push", "-u", "origin", "main")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	head, err := repo.Head(context.Background())
	require.NoError(t, err)
	return root, repo, head
}
