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

package releasenotes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderExample(t *testing.T) {
	t.Parallel()
	raw := `{"highlights":[{"title":"Missing field","body":"errors adds a sentinel for a missing field.","code":"errors.ErrMissing"},{"title":"Dependency","body":"The application requires errors v0.8.0."}],"modules":[{"name":"errors","changes":{"breaking":[],"features":["Add a sentinel for a missing field."],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}},{"name":"app","changes":{"breaking":[],"features":[],"enhancements":["The application prints the validation field path."],"fixed":[],"documentation":[],"dependencies":["Require errors v0.8.0."]}}]}`
	notes, err := Validate(raw, []string{"errors", "app"}, map[string]map[int]bool{
		"errors": {},
		"app":    {},
	})
	require.NoError(t, err)
	repo := "https://github.com/rivaas-dev/rivaas"
	drafted, err := ApplyDraft(notes, map[string]string{"errors": "v0.8.0", "app": "v0.22.0"}, Document{
		Inventory: []InventoryRow{
			{Dir: "app", Previous: "v0.21.0", Current: "v0.22.0", PrevTag: "app/v0.21.0", CurTag: "app/v0.22.0", Status: "Updated"},
			{Dir: "errors", Previous: "v0.7.1", Current: "v0.8.0", PrevTag: "errors/v0.7.1", CurTag: "errors/v0.8.0", Status: "Updated"},
			{Dir: "router", Previous: "v0.15.1", Current: "v0.15.1", PrevTag: "router/v0.15.1", CurTag: "router/v0.15.1", Status: "Unchanged", Group: 1},
		},
		Categories: exampleCategories(),
		ModulePulls: map[string][]Pull{"app": {{
			Number: 121, Title: "app: Print the validation field path.", Author: "octocat",
			URL: repo + "/pull/121",
		}}},
		RepoURL:    repo,
		ProjectTag: "release-2026.12.10",
	})
	require.NoError(t, err)
	assert.Equal(t, exampleMarkdown(repo), drafted.Markdown)
}

func TestFirstSentence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		body, want string
	}{
		{"`WithEvents` was removed. Callers must pass `WithResult`.", "`WithEvents` was removed."},
		{"Require Go 1.26.0 or later. Callers must update.", "Require Go 1.26.0 or later."},
		{"`a.b` is removed. Callers must stop.", "`a.b` is removed."},
		{"`Hooks` was removed", "`Hooks` was removed"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, firstSentence(tc.body))
		})
	}
}

func TestPullTitle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		dir, title, want string
	}{
		{"app", "app: add generic bind methods to Context", "add generic bind methods to Context"},
		{"app", "Sanitize 5xx error details.", "Sanitize 5xx error details"},
		{"middleware/methodoverride", "middleware/methodoverride: keep the slash", "keep the slash"},
		{"app", "binding: add a sentinel", "binding: add a sentinel"},
		{"app", "app: see the [note]", "see the (note)"},
	} {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, pullTitle(tc.dir, tc.title))
		})
	}
}

func TestRejectsLogin(t *testing.T) {
	t.Parallel()
	raw := `{"highlights":[{"title":"Thanks","body":"thanks @octocat"}],"modules":[{"name":"errors","changes":{"breaking":[],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}}]}`
	_, err := Validate(raw, []string{"errors"}, map[string]map[int]bool{"errors": {}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "contributor")
}

func TestEmptyRelease(t *testing.T) {
	t.Parallel()
	drafted, err := EmptyDraft(nil, nil, "https://github.com/rivaas-dev/rivaas", "", "release-2026.12.10")
	require.NoError(t, err)
	assert.Contains(t, drafted.Markdown, "No module changes in this release.")
	assert.Contains(t, drafted.Markdown, "No modules were released.")
	assert.NotContains(t, drafted.Markdown, "## New Contributors")
}

func exampleCategories() []Category {
	return []Category{
		{Title: "Breaking Changes", Labels: []string{"breaking-change"}},
		{Title: "New Features", Labels: []string{"feature"}},
		{Title: "Enhancements", Labels: []string{"enhancement"}},
		{Title: "Bug Fixes", Labels: []string{"bug"}},
		{Title: "Documentation", Labels: []string{"documentation"}},
		{Title: "Dependencies", Labels: []string{"dependencies"}},
		{Title: "Other Changes", Labels: []string{"*"}},
	}
}

func exampleMarkdown(repo string) string {
	return "## Highlights\n" +
		"\n" +
		"### Missing field\n" +
		"\n" +
		"errors adds a sentinel for a missing field.\n" +
		"\n" +
		"```go\n" +
		"errors.ErrMissing\n" +
		"```\n" +
		"\n" +
		"### Dependency\n" +
		"\n" +
		"The application requires errors v0.8.0.\n" +
		"\n" +
		"## Module Versions\n" +
		"\n" +
		"| Module | Previous | Current | Status | Changes |\n" +
		"| --- | --- | --- | --- | --- |\n" +
		"| app | [v0.21.0](" + repo + "/releases/tag/app/v0.21.0) | [v0.22.0](" + repo + "/releases/tag/app/v0.22.0) | Updated | [Compare](" + repo + "/compare/app/v0.21.0...app/v0.22.0) |\n" +
		"| errors | [v0.7.1](" + repo + "/releases/tag/errors/v0.7.1) | [v0.8.0](" + repo + "/releases/tag/errors/v0.8.0) | Updated | [Compare](" + repo + "/compare/errors/v0.7.1...errors/v0.8.0) |\n" +
		"| router | [v0.15.1](" + repo + "/releases/tag/router/v0.15.1) | [v0.15.1](" + repo + "/releases/tag/router/v0.15.1) | Unchanged | N/A |\n" +
		"\n" +
		"## Module Changes\n" +
		"\n" +
		"### errors v0.8.0\n" +
		"\n" +
		"#### New Features\n" +
		"\n" +
		"- Add a sentinel for a missing field.\n" +
		"\n" +
		"### app v0.22.0\n" +
		"\n" +
		"#### Enhancements\n" +
		"\n" +
		"- The application prints the validation field path.\n" +
		"\n" +
		"#### Dependencies\n" +
		"\n" +
		"- Require errors v0.8.0.\n" +
		"\n" +
		"[#121 Print the validation field path](" + repo + "/pull/121) by @octocat\n" +
		"\n" +
		"## Full Changelog\n" +
		"\n" +
		"**Full Changelog**: " + repo + "/commits/release-2026.12.10\n"
}
