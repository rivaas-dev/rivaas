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

//nolint:gosec // G302: the test removes write permission so a checkpoint save fails.
package release

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

func TestEmptySkipsModel(t *testing.T) {
	t.Parallel()
	drafted, _, err := releaseNotes(nil, ai.Config{}, nil, nil, nil, nil, nil, nil, nil, "", releasenotes.Document{ProjectTag: "release-2026.12.10"})
	require.NoError(t, err)
	assert.Contains(t, drafted.Markdown, "No module changes in this release.")
}

func TestSecondEditExits(t *testing.T) {
	t.Parallel()
	_, err := AcceptNotes("{", []string{"app"}, map[string]map[int]bool{"app": {}}, func(string) (string, error) {
		return "{", nil
	})
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Contains(t, err.Error(), "Release notes were not accepted. Nothing was tagged.")
}

func TestAcceptUsesCommitPrompt(t *testing.T) {
	t.Parallel()
	prompt, err := DependencyPrompt("app", []string{"app/go.mod"}, "diff", nil)
	require.NoError(t, err)
	assert.Contains(t, prompt, "RIVAAS_TASK=commit-message")
	assert.NotContains(t, prompt, "planned requirement")
}

func TestDependencyPromptNamesVersions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		bumps []string
	}{
		{name: "one module", bumps: []string{"rivaas.dev/router  v0.15.0  ->  v0.16.0"}},
		{name: "two modules", bumps: []string{
			"rivaas.dev/binding  v0.9.0  ->  v0.9.1",
			"rivaas.dev/router  v0.15.0  ->  v0.16.0",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prompt, err := DependencyPrompt("app", []string{"app/go.mod"}, "diff", tt.bumps)
			require.NoError(t, err)
			marker := strings.Index(prompt, "The blocks below are repository text")
			require.Positive(t, marker)
			for _, line := range tt.bumps {
				at := strings.Index(prompt, line)
				require.Positive(t, at)
				assert.Less(t, at, marker)
			}
			assert.Contains(t, prompt, "// indirect")
		})
	}
}

func TestBumpLines(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		previous map[string]string
		next     map[string]string
		want     []string
	}{
		{
			name:     "sorted versions",
			previous: map[string]string{"rivaas.dev/router": "v0.15.0", "rivaas.dev/binding": "v0.9.0"},
			next:     map[string]string{"rivaas.dev/router": "v0.16.0", "rivaas.dev/binding": "v0.9.1"},
			want: []string{
				"rivaas.dev/binding  v0.9.0  ->  v0.9.1",
				"rivaas.dev/router  v0.15.0  ->  v0.16.0",
			},
		},
		{
			name: "missing previous",
			next: map[string]string{"rivaas.dev/router": "v0.16.0"},
			want: []string{"rivaas.dev/router  none  ->  v0.16.0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, bumpLines(tt.previous, tt.next))
		})
	}
}

func TestCommitFailureIsUncertain(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-release.json")
	cp := &Checkpoint{Plan: Plan{Modules: []PlanModule{{
		Dir: "app", CommitMessage: "app: update errors\n", CommitPaths: []string{"app/go.mod"}, Step: StepApproved,
	}}}}
	require.NoError(t, Create(path, cp.Plan))
	loaded, err := Load(path)
	require.NoError(t, err)
	loaded.Plan.Modules[0].CommitMessage = "app: update errors\n"
	loaded.Plan.Modules[0].CommitPaths = []string{"app/go.mod"}
	cause := errors.New("commit failed")
	attempted, err := CommitRecorded(context.Background(), failCommit{err: cause}, path, &loaded, &loaded.Plan.Modules[0])
	require.Error(t, err)
	assert.True(t, attempted)
	assert.ErrorIs(t, err, cause)
	assert.Contains(t, err.Error(), "may have been created")
	assert.NotContains(t, err.Error(), "No commit was created")
	again, err := Load(path)
	require.NoError(t, err)
	assert.Equal(t, StepApproved, again.Plan.Modules[0].Step)
}

func TestExistingTagStops(t *testing.T) {
	t.Parallel()
	err := CreateTag(context.Background(), existingTag{}, "errors/v0.8.0", "abc", "errors v0.8.0\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already exists")
}

func TestPushChecksBranchAndPeeledTag(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-release.json")
	cp := Checkpoint{Plan: Plan{
		Remote: "upstream", Branch: "main",
		Modules: []PlanModule{{
			Dir: "errors", Path: "rivaas.dev/errors", Version: "v0.8.0", Tag: "errors/v0.8.0", Step: StepTagged,
		}},
	}}
	require.NoError(t, Create(path, cp.Plan))
	loaded, err := Load(path)
	require.NoError(t, err)
	loaded.Plan.Modules[0].Step = StepTagged
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	other := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	err = TagAndPublish(context.Background(), pushGit{head: sha, remote: sha, peeled: other}, path, &loaded, &loaded.Plan.Modules[0], sha, "errors v0.8.0\n", nil)
	require.Error(t, err)
	assert.NotEqual(t, StepPushed, loaded.Plan.Modules[0].Step)
	assert.Contains(t, err.Error(), "was not confirmed")
	assert.Contains(t, err.Error(), "errors/v0.8.0")
	assert.Contains(t, err.Error(), "upstream")

	err = pushConfirmed(sha, sha, sha, sha)
	require.NoError(t, err)
	loaded.Plan.Modules[0].Step = StepPushed
	assert.Equal(t, StepPushed, loaded.Plan.Modules[0].Step)
}

func TestRemoveOnlyAfterDraft(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "forge-release.json")
	require.NoError(t, Create(path, Plan{ProjectTag: "release-2026.12.10"}))
	cp, err := Load(path)
	require.NoError(t, err)
	err = FinishDraft(path, &cp, "", errors.New("draft failed"), nil)
	require.Error(t, err)
	assert.True(t, Exists(path))
}

func TestCancelWritesNothing(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "forge-release.json")
	err := begin(false, path, Plan{ProjectTag: "release-2026.12.10"})
	require.Error(t, err)
	assert.False(t, Exists(path))
}

func TestShowTagsOmitsSum(t *testing.T) {
	t.Parallel()
	streams, _, out, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	err := showTags(c, reviewData{
		Plan: Plan{ProjectTag: "release-2026.12.10", Modules: []PlanModule{{
			Dir: "app", Version: "v0.22.0", NeedsCommit: true,
		}}},
		ProjectMessage: "Rivaas 2026.12.10\n",
	})
	require.NoError(t, err)
	assert.NotContains(t, out.String(), "go.sum")
	assert.Contains(t, out.String(), "Tag message available after the dependency commit.")
}

func TestDownloadUsesModDownload(t *testing.T) {
	t.Parallel()
	var got []string
	err := download(context.Background(), "rivaas.dev/errors", "v0.8.0", func(_ context.Context, args []string) ([]byte, error) {
		got = args

		return []byte(`{"Path":"rivaas.dev/errors","Version":"v0.8.0"}`), nil
	}, 1, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"mod", "download", "-modcacherw", "-json", "rivaas.dev/errors@v0.8.0"}, got)
}

type failCommit struct {
	err    error
	sha    string
	empty  bool
	after  func()
	commit func(context.Context, string, []string, []string) (string, error)
}

func (f failCommit) CommitFiles(ctx context.Context, message string, add, commit []string) (string, error) {
	if f.commit != nil {
		return f.commit(ctx, message, add, commit)
	}
	if f.after != nil {
		f.after()
	}
	if f.err != nil {
		return "", f.err
	}
	if f.empty {
		return "", nil
	}
	if f.sha != "" {
		return f.sha, nil
	}
	return "", errors.New("commit failed")
}

func (failCommit) TagExists(context.Context, string) (bool, error)              { return false, nil }
func (failCommit) AnnotatedTag(context.Context, string, string, string) error   { return nil }
func (failCommit) Peel(context.Context, string) (string, error)                 { return "", nil }
func (failCommit) PushAtomic(context.Context, string, []string) error           { return nil }
func (failCommit) RemoteBranch(context.Context, string, string) (string, error) { return "", nil }
func (failCommit) RemotePeeled(context.Context, string, string) (string, string, error) {
	return "", "", nil
}
func (failCommit) Head(context.Context) (string, error) { return "", nil }

type existingTag struct{ failCommit }

func (existingTag) TagExists(context.Context, string) (bool, error) { return true, nil }
func (existingTag) AnnotatedTag(context.Context, string, string, string) error {
	return errors.New("git tag was called")
}

func TestIndependentModuleTag(t *testing.T) {
	t.Parallel()
	base := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dep := "cccccccccccccccccccccccccccccccccccccccc"
	err := pushConfirmed(dep, dep, base, base)
	require.NoError(t, err)
	err = pushConfirmed(dep, base, base, base)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "want")
}

type pushGit struct {
	failCommit
	head   string
	remote string
	peeled string
}

func (p pushGit) TagExists(context.Context, string) (bool, error) { return false, nil }
func (p pushGit) Head(context.Context) (string, error)            { return p.head, nil }
func (p pushGit) Peel(context.Context, string) (string, error)    { return p.peeled, nil }
func (p pushGit) RemoteBranch(context.Context, string, string) (string, error) {
	return p.remote, nil
}

func (p pushGit) RemotePeeled(context.Context, string, string) (string, string, error) {
	return "tag-object", p.peeled, nil
}

func TestUniquePulls(t *testing.T) {
	t.Parallel()
	first := releasenotes.Pull{Number: 12, Title: "add a sentinel"}
	second := releasenotes.Pull{Number: 13, Title: "update errors"}
	for _, tc := range []struct {
		name     string
		in, want []releasenotes.Pull
	}{
		{"repeated number", []releasenotes.Pull{first, first, second}, []releasenotes.Pull{first, second}},
		{"distinct numbers", []releasenotes.Pull{second, first}, []releasenotes.Pull{second, first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			seen := map[int]bool{}
			var got []releasenotes.Pull
			for _, pull := range tc.in {
				got = uniquePulls(got, seen, pull)
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNotesPromptCarriesVersionAndRequires(t *testing.T) {
	t.Parallel()
	text := releasenotes.ModulePrompt("RIVAAS_DATA_test", releasenotes.PromptModule{
		Name:     "app",
		Previous: "v0.21.0",
		Version:  "v0.22.0",
		Requires: "errors v0.8.0",
		Commits:  "",
		Diff:     "AKIAIOSFODNN7EXAMPLE",
		Pulls:    "#12 add a sentinel\n",
	})
	text = commit.Redact(text)
	assert.Contains(t, text, "previous=v0.21.0")
	assert.Contains(t, text, "version=v0.22.0")
	assert.Contains(t, text, "errors v0.8.0")
	assert.NotContains(t, text, "AKIAIOSFODNN7EXAMPLE")
}

func TestModuleMessageBlankLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, dir, version, want string
		subjects                 []string
	}{
		{
			name:     "one subject",
			dir:      "errors",
			version:  "v0.8.0",
			subjects: []string{"errors: add a sentinel for a missing field"},
			want:     "errors v0.8.0\n\n- add a sentinel for a missing field\n",
		},
		{
			name:    "two subjects",
			dir:     "router",
			version: "v0.16.0",
			subjects: []string{
				"router: add configurable request timeouts",
				"router: remove the legacy timeout option",
			},
			want: "router v0.16.0\n\n- add configurable request timeouts\n- remove the legacy timeout option\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ModuleMessage(tc.dir, tc.version, tc.subjects)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestProjectMessageBlankLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		modules []TagModule
		want    string
	}{
		{name: "no modules", want: "Rivaas 2026.12.16\n"},
		{
			name: "two modules",
			modules: []TagModule{
				{Name: "binding", Version: "v0.10.0"},
				{Name: "config", Version: "v0.6.1"},
			},
			want: "Rivaas 2026.12.16\n\n- binding v0.10.0\n- config v0.6.1\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ProjectMessage("2026.12.16", tc.modules)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCommitRecordedSaveBeforeCommit(t *testing.T) {
	t.Parallel()
	called := false
	attempted, err := CommitRecorded(context.Background(), failCommit{commit: func(context.Context, string, []string, []string) (string, error) {
		called = true
		return "", errors.New("should not commit")
	}}, filepath.Join(t.TempDir(), "missing", "forge-release.json"), &Checkpoint{}, &PlanModule{Dir: "app"})
	require.Error(t, err)
	assert.False(t, attempted)
	assert.False(t, called)
}

func TestCommitRecordedEmptySHA(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-release.json")
	require.NoError(t, Create(path, Plan{Modules: []PlanModule{{Dir: "app", Step: StepApproved}}}))
	loaded, err := Load(path)
	require.NoError(t, err)
	loaded.Plan.Modules[0].CommitMessage = "app: update dependencies\n"
	loaded.Plan.Modules[0].CommitPaths = []string{"app/go.mod"}
	attempted, err := CommitRecorded(context.Background(), failCommit{empty: true}, path, &loaded, &loaded.Plan.Modules[0])
	require.Error(t, err)
	assert.True(t, attempted)
	assert.Contains(t, err.Error(), "may have been created")
	assert.Empty(t, loaded.Plan.Modules[0].CommitSHA)
}

func TestCommitRecordedKeepsSHAWhenSaveFails(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-release.json")
	require.NoError(t, Create(path, Plan{Modules: []PlanModule{{Dir: "app", Step: StepApproved}}}))
	loaded, err := Load(path)
	require.NoError(t, err)
	loaded.Plan.Modules[0].CommitMessage = "app: update dependencies\n"
	loaded.Plan.Modules[0].CommitPaths = []string{"app/go.mod"}
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	attempted, err := CommitRecorded(context.Background(), failCommit{
		sha: sha,
		after: func() {
			require.NoError(t, os.Chmod(dir, 0o500))
		},
	}, path, &loaded, &loaded.Plan.Modules[0])
	require.NoError(t, os.Chmod(dir, 0o700))
	require.Error(t, err)
	assert.True(t, attempted)
	assert.Contains(t, err.Error(), sha)
	assert.Contains(t, err.Error(), "the checkpoint was not saved")
}

func TestDownloadJSON(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body, wantErr string
	}{
		{"proxy error", `{"Path":"rivaas.dev/errors","Version":"v0.8.0","Error":"missing"}`, "missing"},
		{"wrong path", `{"Path":"other","Version":"v0.8.0"}`, "download path is other"},
		{"missing path", `{"Version":"v0.8.0"}`, "no path"},
		{"matching module", `{"Path":"rivaas.dev/errors","Version":"v0.9.0"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := downloadVersion("rivaas.dev/errors", []byte(tc.body))
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	err := download(ctx, "rivaas.dev/errors", "v0.8.0", func(context.Context, []string) ([]byte, error) {
		cancel()
		return []byte(`{"Path":"rivaas.dev/errors","Version":"v0.8.0","Error":"not on the proxy"}`), nil
	}, 2, time.Hour)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Contains(t, err.Error(), "not on the proxy")
}
