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

//nolint:gosec // G204,G304,G306: the test builds a repo, an executable fake go, and hooks.
package release

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
)

func TestPublishOrderOneCommit(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	logPath := filepath.Join(t.TempDir(), "downloads")
	t.Setenv("FORGE_TEST_DOWNLOAD_LOG", logPath)
	var drafted bool
	err := env.publish(t, env.fullPlan(t), commit.UI{
		Edit:    func(*nabat.Context, string, string) (string, error) { return "  app: update dependencies\n", nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}, func(context.Context, string, string, string, string, string) (string, error) {
		drafted = true
		return "https://github.com/rivaas-dev/rivaas/releases/tag/draft", nil
	}, Remove)
	require.NoError(t, err)
	assert.True(t, drafted)
	mod := gitText(t, env.root, "show", "app/v0.13.0:app/go.mod")
	assert.Contains(t, mod, "rivaas.dev/binding v0.9.1")
	assert.Contains(t, mod, "rivaas.dev/router v0.16.0")
	assert.Contains(t, mod, "=> ../binding")
	names := gitText(t, env.root, "show", "--name-only", "--format=", "app/v0.13.0")
	assert.NotContains(t, names, "README")
	downloads := mustRead(t, logPath)
	assert.Equal(t, 1, strings.Count(downloads, "rivaas.dev/app@v0.13.0"))
	assert.Equal(t, 1, strings.Count(downloads, "rivaas.dev/binding@v0.9.1"))
	assert.Equal(t, 1, strings.Count(downloads, "rivaas.dev/router@v0.16.0"))
	assert.Contains(t, env.output(), "Dependency commit · app")
	assert.Contains(t, env.output(), "rivaas.dev/binding  v0.9.0  ->  v0.9.1")
	assert.Contains(t, env.output(), "rivaas.dev/router  v0.15.1  ->  v0.16.0")
	assert.Contains(t, env.output(), "Published")
}

func TestPublishEditorAndDecline(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	original := mustRead(t, filepath.Join(env.root, "app", "go.mod"))
	sentinel := errors.New("editor failed")
	err := env.publish(t, env.appOnly(t), commit.UI{
		Edit: func(*nabat.Context, string, string) (string, error) { return "", sentinel },
	}, failDraft(t), failRemove(t))
	require.ErrorIs(t, err, sentinel)
	assert.NotContains(t, err.Error(), "edit ")
	assert.Equal(t, original, mustRead(t, filepath.Join(env.root, "app", "go.mod")))
	assert.NotContains(t, gitText(t, env.root, "tag"), "app/v0.13.0")

	err = env.publish(t, env.appOnly(t), commit.UI{
		Edit:    func(*nabat.Context, string, string) (string, error) { return "app: update dependencies", nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return false, nil },
	}, failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no commit was created.")
	assert.Equal(t, original, mustRead(t, filepath.Join(env.root, "app", "go.mod")))
}

func TestPublishUncertainCommit(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	writeHook(t, filepath.Join(env.root, ".git", "hooks", "pre-commit"), "#!/bin/sh\necho hook refused the commit >&2\nexit 1\n")
	err := env.publish(t, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "may have been created")
	assert.Contains(t, err.Error(), "hook refused the commit")
	assert.NotContains(t, err.Error(), "already public")
	assert.Contains(t, mustRead(t, filepath.Join(env.root, "app", "go.mod")), "v0.9.1")
}

func TestPublishKeepsUpstreamTags(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	logPath := filepath.Join(t.TempDir(), "downloads")
	t.Setenv("FORGE_TEST_DOWNLOAD_LOG", logPath)
	before := gitText(t, env.bare, "tag")
	plan := env.fullPlan(t)
	plan.Modules[0].Step = StepDownloaded
	plan.Modules[1].Step = StepDownloaded
	sentinel := errors.New("editor failed")
	err := env.publish(t, plan, commit.UI{
		Edit: func(*nabat.Context, string, string) (string, error) { return "", sentinel },
	}, failDraft(t), failRemove(t))
	require.Error(t, err)
	loaded, loadErr := Load(env.state)
	require.NoError(t, loadErr)
	assert.Equal(t, StepDownloaded, loaded.Plan.Modules[0].Step)
	assert.Equal(t, StepDownloaded, loaded.Plan.Modules[1].Step)
	assert.Equal(t, 1, strings.Count(err.Error(), "binding/v0.9.1"))
	assert.Equal(t, 1, strings.Count(err.Error(), "router/v0.16.0"))
	assert.NotContains(t, err.Error(), "app/v0.13.0")
	assert.NotContains(t, gitText(t, env.root, "tag"), "app/v0.13.0")
	assert.Equal(t, before, gitText(t, env.bare, "tag"))
	_, readErr := os.ReadFile(logPath)
	assert.ErrorIs(t, readErr, os.ErrNotExist)
}

func TestPublishPostCommitValidation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	env := newPublishRepo(t)
	installFakeGo(t, "")
	count := filepath.Join(t.TempDir(), "hook-runs")
	writeHook(t, filepath.Join(env.root, ".git", "hooks", "post-commit"), "#!/bin/sh\nprintf 'x\\n' >> "+count+"\nprintf '\\nrequire example.com/extra v1.0.0\\n' >> app/go.mod\ngit add app/go.mod\ngit -c core.hooksPath=/dev/null commit --amend --no-edit --no-verify\n")
	err := env.publishContext(t, ctx, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "example.com/extra")
	assert.NotContains(t, gitText(t, env.root, "tag"), "app/v0.13.0")
	assert.Contains(t, mustRead(t, filepath.Join(env.root, "app", "go.mod")), "example.com/extra")
	assert.Equal(t, "x\n", mustRead(t, count))
}

func TestPublishKnownSHAWhenCheckpointSaveFails(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	writeHook(t, filepath.Join(env.root, ".git", "hooks", "post-commit"), "#!/bin/sh\nchmod 500 .git/rivaas\n")
	checkpoint := filepath.Join(env.root, ".git", "rivaas")
	t.Cleanup(func() {
		if err := os.Chmod(checkpoint, 0o700); err != nil {
			t.Errorf("restore checkpoint mode: %v", err)
		}
	})
	err := env.publish(t, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the checkpoint was not saved")
	assert.Contains(t, err.Error(), "dependency commit")
	assert.NotContains(t, gitText(t, env.root, "tag"), "app/v0.13.0")
}

func TestPublishUnconfirmedAndProjectPush(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	writeHook(t, filepath.Join(env.bare, "hooks", "update"), "#!/bin/sh\ncase \"$1\" in\nrefs/tags/*) echo rejected \"$1\" >&2; exit 1 ;;\nesac\nexit 0\n")
	err := env.publish(t, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "was not confirmed")
	assert.Contains(t, err.Error(), "app/v0.13.0")
	assert.Contains(t, err.Error(), "origin")
	assert.NotContains(t, err.Error(), "already public")
	assert.Contains(t, gitText(t, env.root, "tag"), "app/v0.13.0")

	env = newPublishRepo(t)
	installFakeGo(t, "")
	writeHook(t, filepath.Join(env.bare, "hooks", "update"), "#!/bin/sh\ncase \"$1\" in\nrefs/tags/release-*) echo rejected \"$1\" >&2; exit 1 ;;\nesac\nexit 0\n")
	err = env.publish(t, env.fullPlan(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(err.Error(), "binding/v0.9.1"))
	assert.Equal(t, 1, strings.Count(err.Error(), "router/v0.16.0"))
	assert.Contains(t, err.Error(), "release-2026.12.14")
	assert.Contains(t, err.Error(), "origin")
	idx := strings.Index(err.Error(), "already public:")
	require.GreaterOrEqual(t, idx, 0)
	assert.NotContains(t, err.Error()[idx:], "release-2026.12.14")
}

func TestPublishDownloadAndDraftFailures(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "missing from the proxy")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := env.publishContext(t, ctx, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing from the proxy")
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "app/v0.13.0")
	assert.Equal(t, 1, strings.Count(err.Error(), "app/v0.13.0"))
	loaded, loadErr := Load(env.state)
	require.NoError(t, loadErr)
	assert.Equal(t, StepPushed, loaded.Plan.Modules[0].Step)

	env = newPublishRepo(t)
	installFakeGo(t, "")
	locked := filepath.Join(env.root, ".git", "rivaas")
	t.Setenv("FORGE_TEST_LOCK_CHECKPOINT", locked)
	t.Cleanup(func() {
		if chmodErr := os.Chmod(locked, 0o700); chmodErr != nil {
			t.Errorf("restore checkpoint mode: %v", chmodErr)
		}
	})
	err = env.publish(t, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Equal(t, 1, strings.Count(err.Error(), "app/v0.13.0"))
	assert.Contains(t, err.Error(), "already public")

	env = newPublishRepo(t)
	installFakeGo(t, "")
	sentinel := errors.New("draft failed")
	err = env.publish(t, env.appOnly(t), acceptingUI(), func(context.Context, string, string, string, string, string) (string, error) {
		return "", sentinel
	}, failRemove(t))
	require.ErrorIs(t, err, sentinel)
	assert.True(t, Exists(env.state))
	assert.Equal(t, 1, strings.Count(err.Error(), "app/v0.13.0"))

	env = newPublishRepo(t)
	installFakeGo(t, "")
	url := "https://example.test/drafts/1"
	err = env.publish(t, env.appOnly(t), acceptingUI(), func(context.Context, string, string, string, string, string) (string, error) {
		return url, nil
	}, func(string) error { return sentinel })
	require.Error(t, err)
	assert.ErrorIs(t, err, sentinel)
	assert.Equal(t, 1, strings.Count(err.Error(), url))
	assert.Equal(t, 1, strings.Count(err.Error(), "app/v0.13.0"))
	assert.True(t, Exists(env.state))
	assert.NotContains(t, env.output(), url)
}

type publishEnv struct {
	root, bare, state string
	repo              *git.Repository
	out, errOut       *strings.Builder
}

func newPublishRepo(t *testing.T) *publishEnv {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_AUTHOR_NAME", "Forge")
	t.Setenv("GIT_AUTHOR_EMAIL", "forge@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Forge")
	t.Setenv("GIT_COMMITTER_EMAIL", "forge@example.com")
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "binding", "binding.go"), "package binding\n")
	writeFile(t, filepath.Join(root, "router", "go.mod"), "module rivaas.dev/router\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "router", "router.go"), "package router\n")
	writeFile(t, filepath.Join(root, "app", "go.mod"), appGoMod)
	writeFile(t, filepath.Join(root, "app", "app.go"), "package app\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "modules")
	gitAdd(t, root, "tag", "app/v0.12.0")
	bare := t.TempDir()
	gitAdd(t, bare, "init", "--bare", "-b", "main")
	gitAdd(t, root, "remote", "add", "origin", bare)
	gitAdd(t, root, "push", "-u", "origin", "main")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	state, err := repo.ReleaseState(context.Background())
	require.NoError(t, err)
	return &publishEnv{root: root, bare: bare, state: state, repo: repo}
}

func (e *publishEnv) publish(t *testing.T, plan Plan, ui commit.UI, draft draftFn, remove func(string) error) error {
	t.Helper()
	return e.publishContext(t, context.Background(), plan, ui, draft, remove)
}

func (e *publishEnv) publishContext(t *testing.T, ctx context.Context, plan Plan, ui commit.UI, draft draftFn, remove func(string) error) error {
	t.Helper()
	require.NoError(t, os.RemoveAll(e.state))
	var steps []Step
	for i := range plan.Modules {
		steps = append(steps, plan.Modules[i].Step)
	}
	require.NoError(t, Create(e.state, plan))
	streams, _, out, errOut := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app, nabattest.WithContext(ctx))
	cp, err := Load(e.state)
	require.NoError(t, err)
	for i := range steps {
		cp.Plan.Modules[i].Step = steps[i]
	}
	require.NoError(t, Save(e.state, &cp))
	cp, err = Load(e.state)
	require.NoError(t, err)
	for i := range steps {
		require.Equal(t, steps[i], cp.Plan.Modules[i].Step)
	}
	// The nabat context carries ctx. publishLoaded reads it from c.
	err = publishLoaded(c, e.repo, e.state, "token", &cp, e.view(plan), func(context.Context, string) (commit.Message, error) { //nolint:contextcheck // ctx is set on c above
		return commit.Message{Subject: "update dependencies"}, nil
	}, ui, draft, remove)
	e.out = &strings.Builder{}
	e.errOut = &strings.Builder{}
	e.out.WriteString(out.String())
	e.errOut.WriteString(errOut.String())
	return err
}

func (e *publishEnv) output() string {
	if e.out == nil {
		return ""
	}
	return e.out.String() + e.errOut.String()
}

func (e *publishEnv) view(plan Plan) reviewData {
	return reviewData{
		Plan: plan,
		Files: map[string]ModuleFile{
			"rivaas.dev/binding": {Path: "rivaas.dev/binding", Dir: "binding"},
			"rivaas.dev/router":  {Path: "rivaas.dev/router", Dir: "router"},
			"rivaas.dev/app": {Path: "rivaas.dev/app", Dir: "app", Requires: map[string]string{
				"rivaas.dev/binding": "v0.9.0",
				"rivaas.dev/router":  "v0.15.1",
			}},
		},
		Previous:       map[string]string{"rivaas.dev/app": "v0.12.0"},
		Messages:       map[string]string{"binding": "binding v0.9.1\n", "router": "router v0.16.0\n"},
		ProjectMessage: "Rivaas 2026.12.14\n",
	}
}

func (e *publishEnv) appOnly(t *testing.T) Plan {
	t.Helper()
	head := strings.TrimSpace(gitText(t, e.root, "rev-parse", "HEAD"))
	return Plan{
		Remote: "origin", Branch: "main", Head: head,
		ProjectTag: "release-2026.12.14", ProjectName: "Rivaas 2026.12.14", Notes: "notes\n",
		Modules: []PlanModule{{
			Path: "rivaas.dev/app", Dir: "app", Version: "v0.13.0", Tag: "app/v0.13.0",
			NeedsCommit: true, Step: StepApproved,
			Requires: map[string]string{"rivaas.dev/binding": "v0.9.1", "rivaas.dev/router": "v0.16.0"},
		}},
	}
}

func (e *publishEnv) fullPlan(t *testing.T) Plan {
	t.Helper()
	plan := e.appOnly(t)
	plan.Modules = []PlanModule{
		{Path: "rivaas.dev/binding", Dir: "binding", Version: "v0.9.1", Tag: "binding/v0.9.1", Step: StepApproved},
		{Path: "rivaas.dev/router", Dir: "router", Version: "v0.16.0", Tag: "router/v0.16.0", Step: StepApproved},
		plan.Modules[0],
	}
	return plan
}

func installFakeGo(t *testing.T, downloadErr string) {
	t.Helper()
	dir := t.TempDir()
	body := `#!/bin/sh
set -eu
case " $* " in
*" -modcacherw "*) ;;
*) echo "missing -modcacherw: $*" >&2; exit 1 ;;
esac
if [ "${1:-} ${2:-}" = "mod tidy" ]; then
  exit 0
fi
if [ "${1:-} ${2:-}" = "mod download" ]; then
  spec=""
  for arg in "$@"; do
    case "$arg" in
      *@*) spec=$arg ;;
    esac
  done
  path="${spec%@*}"
  ver="${spec#*@}"
  if [ -n "${FORGE_TEST_DOWNLOAD_LOG:-}" ]; then
    printf '%s\n' "$spec" >> "$FORGE_TEST_DOWNLOAD_LOG"
  fi
  if [ -n "${FORGE_TEST_LOCK_CHECKPOINT:-}" ]; then
    chmod 500 "$FORGE_TEST_LOCK_CHECKPOINT"
  fi
  if [ -n "${FORGE_TEST_DOWNLOAD_ERROR:-}" ]; then
    printf '{"Path":"%s","Version":"%s","Error":"%s"}\n' "$path" "$ver" "$FORGE_TEST_DOWNLOAD_ERROR"
    echo "proxy stderr" >&2
    exit 1
  fi
  printf '{"Path":"%s","Version":"%s"}\n' "$path" "$ver"
  exit 0
fi
echo "unexpected go $*" >&2
exit 1
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "go"), []byte(body), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FORGE_TEST_DOWNLOAD_ERROR", downloadErr)
	if downloadErr == "" {
		t.Setenv("FORGE_TEST_LOCK_CHECKPOINT", "")
	}
}

func writeHook(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o755))
}

func acceptingUI() commit.UI {
	return commit.UI{
		Edit:    func(*nabat.Context, string, string) (string, error) { return "  app: update dependencies\n", nil },
		Confirm: func(*nabat.Context, string) (bool, error) { return true, nil },
	}
}

func failDraft(t *testing.T) draftFn {
	t.Helper()
	return func(context.Context, string, string, string, string, string) (string, error) {
		t.Fatal("draft")
		return "", nil
	}
}

func failRemove(t *testing.T) func(string) error {
	t.Helper()
	return func(string) error {
		t.Fatal("remove")
		return nil
	}
}

func TestPublishExtraPathStopsBeforeTag(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	writeHook(t, filepath.Join(env.root, ".git", "hooks", "pre-commit"), "#!/bin/sh\nprintf 'package app\\n' > app/extra.go\ngit add app/extra.go\n")
	err := env.publish(t, env.appOnly(t), acceptingUI(), failDraft(t), failRemove(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "extra.go")
	assert.NotContains(t, gitText(t, env.root, "tag"), "app/v0.13.0")
	assert.Contains(t, gitText(t, env.root, "show", "--name-only", "--format=", "HEAD"), "app/extra.go")
	assert.Contains(t, mustRead(t, filepath.Join(env.root, "app", "go.mod")), "rivaas.dev/binding v0.9.1")
	loaded, loadErr := Load(env.state)
	require.NoError(t, loadErr)
	assert.Equal(t, StepCommitted, loaded.Plan.Modules[0].Step)
}

func TestVerifyCommittedModuleRejectsParentAndPaths(t *testing.T) {
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module rivaas.dev/app\n\ngo 1.27.0\n")
	writeFile(t, filepath.Join(root, "app", "app.go"), "package app\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "base")
	base := strings.TrimSpace(gitText(t, root, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module rivaas.dev/app\n\ngo 1.27.0\n\nrequire rivaas.dev/binding v0.9.1\n")
	gitAdd(t, root, "add", "app/go.mod")
	gitAdd(t, root, "commit", "-m", "deps")
	parent := strings.TrimSpace(gitText(t, root, "rev-parse", "HEAD"))
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module rivaas.dev/app\n\ngo 1.27.0\n\nrequire rivaas.dev/binding v0.9.2\n")
	writeFile(t, filepath.Join(root, "app", "extra.go"), "package app\n")
	gitAdd(t, root, "add", "app/go.mod", "app/extra.go")
	gitAdd(t, root, "commit", "-m", "both")
	sha := strings.TrimSpace(gitText(t, root, "rev-parse", "HEAD"))
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, parent string
		paths, want  []string
	}{
		{"extra path", parent, []string{"app/go.mod"}, []string{"extra.go"}},
		{"wrong parent", base, []string{"app/go.mod", "app/extra.go"}, []string{"parents", base}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mod := &PlanModule{
				Dir: "app", CommitPaths: tc.paths,
				Requires: map[string]string{"rivaas.dev/binding": "v0.9.2"},
			}
			err = verifyCommittedModule(context.Background(), repo, mod, sha, tc.parent)
			require.Error(t, err)
			for _, text := range tc.want {
				assert.Contains(t, err.Error(), text)
			}
		})
	}
	assert.NotContains(t, gitText(t, root, "tag"), "app/")
}

func TestPushDoesNotFollowUnrelatedTags(t *testing.T) {
	env := newPublishRepo(t)
	installFakeGo(t, "")
	gitAdd(t, env.root, "config", "push.followTags", "true")
	gitAdd(t, env.root, "tag", "-a", "notes-v1", "-m", "unrelated")
	err := env.publish(t, env.appOnly(t), acceptingUI(), func(context.Context, string, string, string, string, string) (string, error) {
		return "https://github.com/rivaas-dev/rivaas/releases/tag/draft", nil
	}, Remove)
	require.NoError(t, err)
	remoteTags := gitText(t, env.bare, "tag")
	assert.Contains(t, remoteTags, "app/v0.13.0")
	assert.Contains(t, remoteTags, "release-2026.12.14")
	assert.NotContains(t, remoteTags, "notes-v1")
}

func gitText(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	return string(out)
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

const appGoMod = "module rivaas.dev/app\n\ngo 1.27.0\n\nrequire (\n\trivaas.dev/binding v0.9.0\n\trivaas.dev/router v0.15.1\n)\n\nreplace rivaas.dev/binding => ../binding\n\nreplace rivaas.dev/router => ../router\n"
