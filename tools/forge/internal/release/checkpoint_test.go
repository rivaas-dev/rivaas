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
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/git"
)

func TestCreateExclusive(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "rivaas", "forge-release.json")
	require.NoError(t, Create(path, Plan{ProjectTag: "release-2026.12.10"}))
	err := Create(path, Plan{})
	require.ErrorIs(t, err, ErrExclusive)
}

func TestSaveRoundTrip(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "forge-release.json")
	plan := Plan{
		Notes: "## Highlights\n",
		Modules: []PlanModule{{
			Dir:           "app",
			CommitMessage: "app: update errors to v0.8.0\n",
			Requires:      map[string]string{"rivaas.dev/errors": "v0.8.0"},
		}},
	}
	require.NoError(t, Create(path, plan))
	cp, err := Load(path)
	require.NoError(t, err)
	cp.Plan.Notes = plan.Notes
	cp.Plan.Modules[0].CommitMessage = plan.Modules[0].CommitMessage
	cp.Plan.Modules[0].Requires = plan.Modules[0].Requires
	require.NoError(t, Save(path, &cp))
	got, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, plan.Notes, got.Plan.Notes)
	assert.Equal(t, plan.Modules[0].CommitMessage, got.Plan.Modules[0].CommitMessage)
	assert.Equal(t, plan.Modules[0].Requires, got.Plan.Modules[0].Requires)
}

func TestReportStops(t *testing.T) {
	t.Parallel()
	_, out, errOut, err := runReport(t, &fakeGit{}, Checkpoint{
		Plan: Plan{ProjectTag: "release-2026.12.10", Modules: []PlanModule{{Dir: "app", Version: "v0.22.0", Tag: "app/v0.22.0", Step: StepApproved}}},
	})
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Contains(t, err.Error(), "Forge will not continue it.")
	assert.Contains(t, errOut+out, "Forge will not continue it.")
}

func TestReportTagMismatch(t *testing.T) {
	t.Parallel()
	_, out, _, err := runReport(t, &fakeGit{peel: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}, Checkpoint{
		Plan: Plan{Modules: []PlanModule{{
			Dir: "errors", Version: "v0.8.0", Tag: "errors/v0.8.0", Step: StepTagged,
			TagSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		}}},
	})
	require.Error(t, err)
	assert.Contains(t, out, "Forge will not move it.")
}

func TestReportUncertainPush(t *testing.T) {
	t.Parallel()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	_, out, _, err := runReport(t, &fakeGit{peel: sha, head: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", remote: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", pushed: sha}, Checkpoint{
		Plan: Plan{
			Remote: "upstream", Branch: "main", ProjectTag: "release-2026.12.10",
			Modules: []PlanModule{{
				Dir: "errors", Version: "v0.8.0", Tag: "errors/v0.8.0", Step: StepTagged, TagSHA: sha,
			}},
		},
	})
	require.Error(t, err)
	assert.Contains(t, out, "The push may have succeeded.")
	assert.Contains(t, out, "matches local HEAD")
	assert.Contains(t, out, "GitHub draft status was not checked.")
}

func TestReportDoesNotInvokeGitWrite(t *testing.T) {
	t.Parallel()
	fake := &fakeGit{t: t}
	_, _, _, err := runReport(t, fake, Checkpoint{Plan: Plan{ProjectTag: "release-2026.12.10"}})
	require.Error(t, err)
	assert.Zero(t, fake.writes)
}

type fakeGit struct {
	t      *testing.T
	peel   string
	head   string
	remote string
	pushed string
	writes int
}

func (f *fakeGit) ReleaseState(context.Context) (string, error) {
	return "/tmp/forge-release.json", nil
}

func (f *fakeGit) Head(context.Context) (string, error) { return f.head, nil }

func (f *fakeGit) RemoteBranch(context.Context, string, string) (string, error) {
	return f.remote, nil
}

func (f *fakeGit) Peel(context.Context, string) (string, error) { return f.peel, nil }

func (f *fakeGit) RemotePeeled(context.Context, string, string) (string, string, error) {
	return "", f.pushed, nil
}

func (f *fakeGit) CommitFiles(context.Context, string, []string, []string) (string, error) {
	f.writes++
	if f.t != nil {
		f.t.Fatal("commit")
	}

	return "", nil
}

func (f *fakeGit) AnnotatedTag(context.Context, string, string, string) error {
	f.writes++
	if f.t != nil {
		f.t.Fatal("tag")
	}

	return nil
}

func (f *fakeGit) PushAtomic(context.Context, string, []string) error {
	f.writes++
	if f.t != nil {
		f.t.Fatal("push")
	}

	return nil
}

func TestDirtyCheckpointReports(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	gitCmd(t, dir, "init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("local\n"), 0o600))
	repo, err := git.Open(t.Context(), dir)
	require.NoError(t, err)
	state, err := repo.ReleaseState(t.Context())
	require.NoError(t, err)
	require.NoError(t, Create(state, Plan{
		ProjectTag: "release-2026.12.10",
		Modules:    []PlanModule{{Dir: "app", Version: "v0.1.0", Tag: "app/v0.1.0", Step: StepApproved}},
	}))
	prev := lookupDraft
	lookupDraft = func(context.Context, string) string {
		return "GitHub draft status was not checked. No token was available."
	}
	t.Cleanup(func() { lookupDraft = prev })

	streams, _, _, _ := nabattest.NewIO()
	var runErr error
	app := nabat.MustNew("forge",
		nabat.WithIO(streams),
		nabat.WithCommand("release", nabat.WithRun(func(c *nabat.Context) error {
			runErr = Run(c, ai.Config{}, repo)

			return runErr
		})),
	)
	err = nabattest.Run(t, app, []string{"release"})
	require.Error(t, err)
	assert.Contains(t, runErr.Error(), "Forge will not continue it.")
	assert.NotContains(t, runErr.Error(), "nothing was fetched")
}

func gitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...) //nolint:gosec // G204: arguments are the test git invocation
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}

func runReport(t *testing.T, repo gitView, cp Checkpoint) (string, string, string, error) {
	t.Helper()
	prev := lookupDraft
	lookupDraft = func(context.Context, string) string {
		return "GitHub draft status was not checked. No token was available."
	}
	t.Cleanup(func() { lookupDraft = prev })
	streams, _, out, errOut := nabattest.NewIO()
	var runErr error
	app := nabat.MustNew("forge",
		nabat.WithIO(streams),
		nabat.WithCommand("release", nabat.WithRun(func(c *nabat.Context) error {
			runErr = Report(c, repo, cp)

			return runErr
		})),
	)
	err := nabattest.Run(t, app, []string{"release"})

	return "", out.String(), errOut.String(), err
}
