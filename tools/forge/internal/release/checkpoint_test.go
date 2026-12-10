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
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"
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
	writes int
}

func (f *fakeGit) ReleaseState(context.Context) (string, error) {
	return "/tmp/forge-release.json", nil
}

func (f *fakeGit) Peel(context.Context, string) (string, error) { return f.peel, nil }

func (f *fakeGit) RemotePeeled(context.Context, string, string) (string, string, error) {
	return "", "", nil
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

func runReport(t *testing.T, repo gitView, cp Checkpoint) (string, string, string, error) {
	t.Helper()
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
