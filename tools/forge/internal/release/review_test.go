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
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"

	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

func TestReviewNavigationAndCancel(t *testing.T) {
	t.Parallel()
	view := exampleReview()
	var choices, currents []string
	choose := func(_ *nabat.Context, _ string, _ []string, current string) (string, error) {
		next := []string{
			"Review release notes",
			"Highlights",
			"Back",
			"Review tag messages",
			"Review dependency updates",
			"Cancel release",
		}
		if len(choices) >= len(next) {
			return "", errors.New("too many choices")
		}
		item := next[len(choices)]
		choices = append(choices, item)
		currents = append(currents, current)
		return item, nil
	}
	streams, _, out, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	ok, err := review(c, &view, choose, func(*nabat.Context) (bool, error) {
		t.Fatal("confirm")
		return false, nil
	})
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, []string{
		"Review release notes",
		"Highlights",
		"Module Versions",
		"Review tag messages",
		"Review dependency updates",
		"Continue to confirmation",
	}, currents)
	assert.Contains(t, out.String(), "Routes can set a timeout")
	assert.Contains(t, out.String(), "Tag message available after the dependency commit.")
	assert.Contains(t, out.String(), "1 dependency commit required")
	assert.NotContains(t, out.String(), "\r")

	sentinel := errors.New("confirm failed")
	_, err = review(c, &view, func(*nabat.Context, string, []string, string) (string, error) {
		return "Continue to confirmation", nil
	}, func(*nabat.Context) (bool, error) {
		return false, sentinel
	})
	require.ErrorIs(t, err, sentinel)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.SetContext(ctx)
	ok, err = review(c, &view, func(*nabat.Context, string, []string, string) (string, error) {
		return "Continue to confirmation", nil
	}, func(*nabat.Context) (bool, error) {
		return false, nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.False(t, ok)
}

func TestShowConfirmationWriteError(t *testing.T) {
	t.Parallel()
	app := nabat.MustNew("forge", nabat.WithIO(nabat.NewIO(os.Stdin, failWriter{}, io.Discard)))
	c := nabattest.Context(t, app)
	err := showConfirmation(c, exampleReview())
	require.ErrorIs(t, err, errWrite)
	assert.NotContains(t, err.Error(), `Type "release" to confirm`)
}

func TestGoSummary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		facts []goFact
		want  []string
	}{
		{
			name: "versions align and a directory is grouped",
			facts: []goFact{
				{Dir: "config", Kind: "go", Next: "1.26.10"},
				{Dir: "logging", Kind: "go", Next: "1.26.0"},
				{Dir: "metrics", Kind: "go", Next: "1.26.0"},
				{Dir: "middleware/accesslog", Kind: "go", Next: "1.26.0"},
				{Dir: "middleware/basicauth", Kind: "go", Next: "1.26.0"},
				{Dir: "app", Kind: "go", Next: "1.27.0"},
			},
			want: []string{
				"1.26.10  config",
				"1.26.0   logging, metrics",
				"         middleware: accesslog, basicauth",
				"1.27.0   app",
			},
		},
		{
			name:  "one nested module stays inline",
			facts: []goFact{{Dir: "middleware/accesslog", Kind: "go", Next: "1.26.0"}},
			want:  []string{"1.26.0  middleware/accesslog"},
		},
		{
			name: "toolchain and a first release",
			facts: []goFact{
				{Dir: "binding", Kind: "toolchain", Next: "go1.27.0"},
				{Dir: "app", Kind: "initial", Next: "1.27.0"},
			},
			want: []string{
				"toolchain go1.27.0  binding",
				"requires 1.27.0  app",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, goSummary(tc.facts))
		})
	}
}

func TestSummaryGoAndBreaking(t *testing.T) {
	t.Parallel()
	streams, _, out, errOut := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	view := exampleReview()
	view.Go = []string{
		"1.26.10  config",
		"1.26.0   logging",
		"         middleware: accesslog, basicauth",
	}
	view.Warnings = []string{
		"binding",
		"  `WithEvents` was removed.",
		"",
		"app",
		"  `Hooks` was removed.",
	}
	showSummary(c, view)
	text := out.String()
	assert.Contains(t, text, "1.26.10  config")
	assert.Contains(t, text, "middleware: accesslog, basicauth")
	assert.NotContains(t, text, "Planned Go requirement")
	assert.Contains(t, text, "`WithEvents` was removed.")
	assert.Contains(t, text, "`Hooks` was removed.")
	assert.Contains(t, errOut.String(), "binding")
	assert.Contains(t, errOut.String(), "app")
	assert.NotContains(t, text+"\n"+errOut.String(), "Breaking change")
}

func TestSummaryTableAndNarrowFields(t *testing.T) {
	t.Parallel()
	streams, _, out, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	view := exampleReview()
	view.Plan.Modules = append(view.Plan.Modules, PlanModule{
		Path: "rivaas.dev/middleware/methodoverride", Dir: "middleware/methodoverride", Version: "v0.2.0",
	})
	view.Bump["rivaas.dev/middleware/methodoverride"] = "minor"
	showSummary(c, view)
	assertOutput(t, out.String(), []string{
		"Module",
		"Commit + tag",
		"Planned release. Nothing is tagged yet.",
		"0 major, 3 minor, 2 patch",
		"5 planned",
		"1 planned",
		"middleware/methodoverride",
	}, []string{"| Module |", "\r"})
}

func TestGoDirectiveWarnings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		next, prev string
		up         bool
	}{
		{"1.27.0", "1.26", true},
		{"1.27.0", "1.27", false},
		{"1.10", "1.9", true},
		{"1.9", "1.10", false},
	} {
		t.Run(tc.next+" from "+tc.prev, func(t *testing.T) {
			t.Parallel()
			up, err := goIncreased(tc.next, tc.prev)
			require.NoError(t, err)
			assert.Equal(t, tc.up, up)
		})
	}

	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.26\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "base")
	gitAdd(t, root, "tag", "binding/v0.9.0")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	modules := []PlanModule{{Path: "rivaas.dev/binding", Dir: "binding"}}
	files := map[string]ModuleFile{"rivaas.dev/binding": {Path: "rivaas.dev/binding", Dir: "binding", Go: "1.27.0"}}
	info, warnings, _, err := goLines(context.Background(), repo, modules, files, map[string]string{"rivaas.dev/binding": "v0.9.0"})
	require.NoError(t, err)
	assert.Empty(t, info)
	assert.Equal(t, []string{"Planned Go requirement: 1.27.0 or later (binding)."}, warnings)

	files["rivaas.dev/binding"] = ModuleFile{Path: "rivaas.dev/binding", Dir: "binding", Go: "1.27.0"}
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.27\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "go")
	gitAdd(t, root, "tag", "-f", "binding/v0.9.0")
	_, warnings, _, err = goLines(context.Background(), repo, modules, files, map[string]string{"rivaas.dev/binding": "v0.9.0"})
	require.NoError(t, err)
	assert.Empty(t, warnings)

	_, warnings, _, err = goLines(context.Background(), repo, modules, files, map[string]string{"rivaas.dev/binding": "v9.9.9"})
	require.NoError(t, err)
	assert.Empty(t, warnings)

	info, warnings, _, err = goLines(context.Background(), repo, modules, files, nil)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	assert.Equal(t, []string{"Requires Go 1.27.0 or later: binding."}, info)
}

func TestGoToolchainIsSeparateFromTheDirective(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.26.0\n\ntoolchain go1.26.0\n")
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module rivaas.dev/app\n\ngo 1.26.0\n\ntoolchain go1.26.0\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "base")
	gitAdd(t, root, "tag", "binding/v0.9.0")
	gitAdd(t, root, "tag", "app/v0.12.0")
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.26.0\n\ntoolchain go1.27.0\n")
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module rivaas.dev/app\n\ngo 1.27.0\n\ntoolchain go1.26.0\n")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	modules := []PlanModule{
		{Path: "rivaas.dev/app", Dir: "app"},
		{Path: "rivaas.dev/binding", Dir: "binding"},
	}
	files := map[string]ModuleFile{
		"rivaas.dev/app":     {Go: "1.27.0"},
		"rivaas.dev/binding": {Go: "1.26.0"},
	}
	info, warnings, _, err := goLines(context.Background(), repo, modules, files, map[string]string{
		"rivaas.dev/app": "v0.12.0", "rivaas.dev/binding": "v0.9.0",
	})
	require.NoError(t, err)
	assert.Empty(t, info)
	assert.Equal(t, []string{
		"Planned Go requirement: 1.27.0 or later (app).",
		"Planned toolchain: go1.27.0 (binding).",
	}, warnings)
}

func TestNotesPreviewMatchesApprovedMarkdown(t *testing.T) {
	t.Parallel()
	view := exampleReview()
	view.Inventory = append(view.Inventory, releasenotes.InventoryRow{
		Dir: "middleware/methodoverride", Previous: "v0.1.0", Current: "v0.2.0", Status: "Updated",
	})
	streams, _, out, _ := nabattest.NewIO()
	app := nabat.MustNew("forge", nabat.WithIO(streams))
	c := nabattest.Context(t, app)
	err := showNotes(c, &view, func(_ *nabat.Context, _ string, _ []string, current string) (string, error) {
		if current == "Highlights" {
			return "Module Versions", nil
		}
		return "Back", nil
	})
	require.NoError(t, err)
	assertOutput(t, out.String(), []string{"middleware/methodoverride", "v0.2.0"}, []string{"| Module |"})
	notes := []string{"| Module | Previous | Current | Status | Changes |"}
	for _, row := range releasenotes.SortedInventory(exampleDocument().Inventory) {
		notes = append(notes, row.Dir)
	}
	assertOutput(t, view.Plan.Notes, notes, nil)
}

func assertOutput(t *testing.T, text string, want, absent []string) {
	t.Helper()
	for _, item := range want {
		assert.Contains(t, text, item)
	}
	for _, item := range absent {
		assert.NotContains(t, text, item)
	}
}

func TestGoLinesCancelDuringLastRead(t *testing.T) {
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "binding", "go.mod"), "module rivaas.dev/binding\n\ngo 1.26\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "base")
	gitAdd(t, root, "tag", "binding/v0.9.0")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &cancelOnWait{Context: parent, stop: cancel}
	modules := []PlanModule{
		{Path: "rivaas.dev/skipped", Dir: "skipped"},
		{Path: "rivaas.dev/binding", Dir: "binding"},
	}
	files := map[string]ModuleFile{
		"rivaas.dev/skipped": {Path: "rivaas.dev/skipped", Dir: "skipped"},
		"rivaas.dev/binding": {Path: "rivaas.dev/binding", Dir: "binding", Go: "1.27.0"},
	}
	_, _, _, err = goLines(ctx, repo, modules, files, map[string]string{"rivaas.dev/binding": "v0.9.0"})
	require.ErrorIs(t, err, context.Canceled)
}

type cancelOnWait struct {
	context.Context
	once sync.Once
	stop context.CancelFunc
}

func (c *cancelOnWait) Done() <-chan struct{} {
	c.once.Do(c.stop)
	return c.Context.Done()
}

func TestFourModuleDraft(t *testing.T) {
	t.Parallel()
	doc := exampleDocument()
	drafted, err := releasenotes.Draft(doc)
	require.NoError(t, err)
	assert.Equal(t, exampleMarkdown, drafted.Markdown)
	assert.NotContains(t, drafted.Markdown, "app: update dependencies")
	assert.Equal(t, []string{
		"router",
		"  The legacy `WithTimeout` option has been removed.",
	}, drafted.Breaking)
	var titles []string
	for _, section := range drafted.Sections {
		titles = append(titles, section.Title)
	}
	assert.Equal(t, []string{"Highlights", "Module Versions", "Module Changes", "Full Changelog"}, titles)
	assert.Contains(t, drafted.Sections[2].Markdown, "```go\nrouter.WithRequestTimeout(d)\n```")
	assert.NotContains(t, drafted.Markdown, "## Migration Guide")
}

func exampleReview() reviewData {
	doc := exampleDocument()
	drafted, err := releasenotes.Draft(doc)
	if err != nil {
		panic(err)
	}
	return reviewData{
		Plan: Plan{
			Remote: "upstream", Branch: "main", ProjectName: "Rivaas 2026.12.14",
			ProjectTag: "release-2026.12.14", Notes: drafted.Markdown,
			Modules: []PlanModule{
				{Path: "rivaas.dev/binding", Dir: "binding", Version: "v0.9.1", Tag: "binding/v0.9.1"},
				{Path: "rivaas.dev/router", Dir: "router", Version: "v0.16.0", Tag: "router/v0.16.0"},
				{Path: "rivaas.dev/validation", Dir: "validation", Version: "v0.7.2", Tag: "validation/v0.7.2"},
				{Path: "rivaas.dev/app", Dir: "app", Version: "v0.13.0", Tag: "app/v0.13.0", NeedsCommit: true, Requires: map[string]string{
					"rivaas.dev/binding": "v0.9.1", "rivaas.dev/router": "v0.16.0", "rivaas.dev/validation": "v0.7.2",
				}},
			},
		},
		Files: map[string]ModuleFile{"rivaas.dev/app": {Requires: map[string]string{
			"rivaas.dev/binding": "v0.9.0", "rivaas.dev/router": "v0.15.1", "rivaas.dev/validation": "v0.7.1",
		}}},
		Previous: map[string]string{
			"rivaas.dev/binding": "v0.9.0", "rivaas.dev/router": "v0.15.1",
			"rivaas.dev/validation": "v0.7.1", "rivaas.dev/app": "v0.12.0",
		},
		Messages: map[string]string{
			"binding":    "binding v0.9.1\n",
			"router":     "router v0.16.0\n",
			"validation": "validation v0.7.2\n",
		},
		ProjectMessage: "Rivaas 2026.12.14\n",
		Bump: map[string]string{
			"rivaas.dev/binding": "patch", "rivaas.dev/router": "minor",
			"rivaas.dev/validation": "patch", "rivaas.dev/app": "minor",
		},
		Sections:  drafted.Sections,
		Warnings:  drafted.Breaking,
		Inventory: doc.Inventory,
	}
}

func exampleDocument() releasenotes.Document {
	return releasenotes.Document{
		Highlights: []releasenotes.Highlight{{
			Title: "Request timeouts",
			Body:  "Routes can set a timeout with `WithRequestTimeout`. `WithTimeout` has been removed.",
			Code:  "router.WithRequestTimeout(2 * time.Second)",
		}},
		Inventory: []releasenotes.InventoryRow{
			{Dir: "app", Previous: "v0.12.0", Current: "v0.13.0", PrevTag: "app/v0.12.0", CurTag: "app/v0.13.0", Status: "Updated"},
			{Dir: "binding", Previous: "v0.9.0", Current: "v0.9.1", PrevTag: "binding/v0.9.0", CurTag: "binding/v0.9.1", Status: "Updated"},
			{Dir: "router", Previous: "v0.15.1", Current: "v0.16.0", PrevTag: "router/v0.15.1", CurTag: "router/v0.16.0", Status: "Updated"},
			{Dir: "validation", Previous: "v0.7.1", Current: "v0.7.2", PrevTag: "validation/v0.7.1", CurTag: "validation/v0.7.2", Status: "Updated"},
		},
		Modules: []releasenotes.ModuleChange{
			{Dir: "binding", Version: "v0.9.1", Changes: emptyChanges()},
			{Dir: "router", Version: "v0.16.0", Changes: releasenotes.ModelChanges{
				Breaking: []releasenotes.Breaking{{
					Body: "The legacy `WithTimeout` option has been removed. Use `WithRequestTimeout`.",
					Code: "router.WithRequestTimeout(d)",
				}},
				Features: []string{"Set a timeout for each route with WithRequestTimeout."},
			}},
			{Dir: "validation", Version: "v0.7.2", Changes: emptyChanges()},
			{Dir: "app", Version: "v0.13.0", Changes: releasenotes.ModelChanges{
				Dependencies: []string{"Update binding to v0.9.1, router to v0.16.0, and validation to v0.7.2."},
			}},
		},
		Categories:      releaseCategories(),
		RepoURL:         repoURL,
		PreviousProject: "release-2026.12.13",
		ProjectTag:      "release-2026.12.14",
	}
}

func emptyChanges() releasenotes.ModelChanges {
	return releasenotes.ModelChanges{}
}

func releaseCategories() []releasenotes.Category {
	return []releasenotes.Category{
		{Title: "Breaking Changes", Labels: []string{"breaking-change"}},
		{Title: "New Features", Labels: []string{"feature"}},
		{Title: "Enhancements", Labels: []string{"enhancement"}},
		{Title: "Bug Fixes", Labels: []string{"bug"}},
		{Title: "Documentation", Labels: []string{"documentation"}},
		{Title: "Dependencies", Labels: []string{"dependencies"}},
		{Title: "Other Changes", Labels: []string{"*"}},
	}
}

var exampleMarkdown = "## Highlights\n\n### Request timeouts\n\n" +
	"Routes can set a timeout with `WithRequestTimeout`. `WithTimeout` has been removed.\n\n" +
	"```go\nrouter.WithRequestTimeout(2 * time.Second)\n```\n\n" +
	`## Module Versions

| Module | Previous | Current | Status | Changes |
| --- | --- | --- | --- | --- |
| app | [v0.12.0](https://github.com/rivaas-dev/rivaas/releases/tag/app/v0.12.0) | [v0.13.0](https://github.com/rivaas-dev/rivaas/releases/tag/app/v0.13.0) | Updated | [Compare](https://github.com/rivaas-dev/rivaas/compare/app/v0.12.0...app/v0.13.0) |
| binding | [v0.9.0](https://github.com/rivaas-dev/rivaas/releases/tag/binding/v0.9.0) | [v0.9.1](https://github.com/rivaas-dev/rivaas/releases/tag/binding/v0.9.1) | Updated | [Compare](https://github.com/rivaas-dev/rivaas/compare/binding/v0.9.0...binding/v0.9.1) |
| router | [v0.15.1](https://github.com/rivaas-dev/rivaas/releases/tag/router/v0.15.1) | [v0.16.0](https://github.com/rivaas-dev/rivaas/releases/tag/router/v0.16.0) | Updated | [Compare](https://github.com/rivaas-dev/rivaas/compare/router/v0.15.1...router/v0.16.0) |
| validation | [v0.7.1](https://github.com/rivaas-dev/rivaas/releases/tag/validation/v0.7.1) | [v0.7.2](https://github.com/rivaas-dev/rivaas/releases/tag/validation/v0.7.2) | Updated | [Compare](https://github.com/rivaas-dev/rivaas/compare/validation/v0.7.1...validation/v0.7.2) |

## Module Changes

### binding v0.9.1

No notable changes.

### router v0.16.0

#### Breaking Changes

` + "The legacy `WithTimeout` option has been removed. Use `WithRequestTimeout`.\n\n```go\nrouter.WithRequestTimeout(d)\n```\n" + `
#### New Features

- Set a timeout for each route with WithRequestTimeout.

### validation v0.7.2

No notable changes.

### app v0.13.0

#### Dependencies

- Update binding to v0.9.1, router to v0.16.0, and validation to v0.7.2.

## Full Changelog

**Full Changelog**: https://github.com/rivaas-dev/rivaas/compare/release-2026.12.13...release-2026.12.14
`

var errWrite = errors.New("write failed")

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errWrite }
