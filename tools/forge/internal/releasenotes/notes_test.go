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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModulePromptIsOneModule(t *testing.T) {
	t.Parallel()

	text := ModulePrompt("RIVAAS_DATA_test", PromptModule{
		Name:     "app",
		Previous: "v0.21.0",
		Version:  "v0.22.0",
		Requires: "errors v0.8.0",
		Commits:  "add a sentinel",
		Diff:     strings.Repeat("x", diffLimit+10),
		Pulls:    "#12 add a sentinel\n",
	})
	assert.Contains(t, text, "previous=v0.21.0")
	assert.Contains(t, text, "version=v0.22.0")
	assert.Contains(t, text, "errors v0.8.0")
	assert.Contains(t, text, "[diff truncated]")
	assert.NotContains(t, text, strings.Repeat("x", diffLimit+1))
	assert.Contains(t, text, "one module")
}

func TestHighlightsPromptUsesModuleNotes(t *testing.T) {
	t.Parallel()

	text := HighlightsPrompt("RIVAAS_DATA_test", []ModelModule{{
		Name: "app",
		Changes: map[string][]string{
			"breaking":      {},
			"features":      {"Add a sentinel for a missing field"},
			"enhancements":  {},
			"fixed":         {},
			"documentation": {},
			"dependencies":  {},
		},
		Migration: []string{},
	}})
	assert.Contains(t, text, "features: Add a sentinel for a missing field")
	assert.NotContains(t, text, "diff:")
	assert.Contains(t, text, "highlights")
}

func TestParseModuleAndHighlights(t *testing.T) {
	t.Parallel()

	raw := `{
		"name": "app",
		"changes": {
			"breaking": [],
			"features": ["Add a sentinel for a missing field"],
			"enhancements": [],
			"fixed": [],
			"documentation": [],
			"dependencies": []
		},
		"migration": []
	}`
	mod, err := ParseModule(raw, "app", map[int]bool{12: true})
	require.NoError(t, err)
	assert.Equal(t, "app", mod.Name)

	_, err = ParseModule(raw, "errors", map[int]bool{})
	require.Error(t, err)

	missing := strings.Replace(raw, `"fixed": [],`, "", 1)
	filled, err := ParseModule(missing, "app", nil)
	require.NoError(t, err)
	assert.Empty(t, filled.Changes["fixed"])
	assert.Empty(t, filled.Changes["documentation"])

	withPR := strings.Replace(raw, "Add a sentinel for a missing field", "See #12", 1)
	_, err = ParseModule(withPR, "app", map[int]bool{})
	require.Error(t, err)
	_, err = ParseModule(withPR, "app", map[int]bool{12: true})
	require.NoError(t, err)

	_, err = ParseModule(strings.Replace(raw, "Add a sentinel", "Add a sentinel @ada", 1), "app", nil)
	require.Error(t, err)

	_, err = ParseModule(strings.Replace(raw, `"name": "app"`, `"name": "app", "version": "v0.22.0", "previous": "v0.21.0"`, 1), "app", nil)
	require.Error(t, err)

	_, err = ParseModule(strings.Replace(raw, `"name": "app"`, `"name": "app", "summary": "no"`, 1), "app", nil)
	require.Error(t, err)

	highlights, err := ParseHighlights(`{"highlights":[{"title":"Missing field","body":"A new sentinel reports a missing field","code":"errors.ErrMissing"}]}`, nil)
	require.NoError(t, err)
	assert.Equal(t, []Highlight{{Title: "Missing field", Body: "A new sentinel reports a missing field", Code: "errors.ErrMissing"}}, highlights)

	_, err = ParseHighlights(`{"highlights":[{"title":"Pull","body":"See #12"}]}`, nil)
	require.Error(t, err)
	_, err = ParseHighlights(`{"highlights":[{"title":"Pull","body":"See #12"}]}`, map[int]bool{12: true})
	require.NoError(t, err)
	_, err = ParseHighlights(`{"highlights":[{"title":"Broken","body":"one\ntwo"}]}`, nil)
	require.Error(t, err)
}

func TestCollapseKeepsBreakingAndDropsDirectiveNotes(t *testing.T) {
	t.Parallel()
	raw := `{
		"name": "app",
		"changes": {
			"breaking": ["BindStrict was removed."],
			"features": ["` + "`BindStrict`" + ` was removed."],
			"enhancements": [],
			"fixed": [],
			"documentation": [],
			"dependencies": ["The module requires Go 1.27.", "Update binding to v0.9.1."]
		},
		"migration": []
	}`
	mod, err := ParseModule(raw, "app", nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		key  string
		want []string
	}{
		{"breaking", []string{"BindStrict was removed."}},
		{"features", []string{}},
		{"dependencies", []string{"Update binding to v0.9.1."}},
	} {
		assert.Equal(t, tc.want, mod.Changes[tc.key])
	}

	kept := DropCopiedHighlights([]Highlight{
		{Title: "Binding", Body: "`BindStrict` was removed."},
		{Title: "Bind", Body: "Context bind methods replace BindStrict."},
	}, []ModelModule{mod})
	assert.Equal(t, []Highlight{{Title: "Bind", Body: "Context bind methods replace BindStrict."}}, kept)
}

func TestParseModuleRejectsExtraFields(t *testing.T) {
	t.Parallel()
	body := `"changes":{"breaking":[],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]},"migration":[]`
	for _, tc := range []struct {
		name, raw string
	}{
		{"flat breaking", `{"name":"openapi","breaking":["Operation was renamed."],"migration":[]}`},
		{"version", `{"name":"openapi","version":"v0.22.0",` + body + `}`},
		{"previous", `{"name":"openapi","previous":"v0.21.0",` + body + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseModule(tc.raw, "openapi", nil)
			require.Error(t, err)
		})
	}
}

func TestDirectiveNote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"The module requires Go 1.27.", true},
		{"Update the toolchain to go1.27.0.", true},
		{"The go directive is now 1.27.", true},
		{"Raise the minimum Go version to 1.27.", true},
		{"Update binding to v0.9.1.", false},
		{"The module requires golang.org/x/mod v0.22.0.", false},
	} {
		t.Run(tc.line, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, directiveNote(tc.line))
		})
	}
}

func TestPackDiffKeepsExportedGo(t *testing.T) {
	t.Parallel()
	api := "diff --git a/app/bind.go b/app/bind.go\n@@\n-func BindStrict() {\n+func Bind() {\n"
	later := "diff --git a/app/openapi_state.go b/app/openapi_state.go\n-func (s *openapiState) UIConfig() openapi.UIConfig {\n+func (s *openapiState) UIConfig() openapi.UISnapshot {\n"
	for _, tc := range []struct {
		name         string
		diff         string
		want, absent []string
	}{
		{
			name:   "tests and sums",
			diff:   "diff --git a/app/app_test.go b/app/app_test.go\n" + strings.Repeat("+noise\n", 4000) + "diff --git a/app/go.sum b/app/go.sum\n+" + strings.Repeat("h", 200) + "\n" + api,
			want:   []string{"func Bind", "func BindStrict", "files omitted"},
			absent: []string{strings.Repeat("h", 80)},
		},
		{
			name:   "large file",
			diff:   "diff --git a/app/bind.go b/app/bind.go\n" + strings.Repeat("+// comment\n", 3000) + "-func BindStrict() {\n+func Bind() {\n" + later,
			want:   []string{"BindStrict", "UISnapshot"},
			absent: []string{"comment"},
		},
		{
			name: "fields do not hide a signature",
			diff: "diff --git a/app/mcp.go b/app/mcp.go\n" + strings.Repeat("+Field int\n", 3000) + later,
			want: []string{"UISnapshot"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			packed := packDiff(tc.diff)
			for _, want := range tc.want {
				assert.Contains(t, packed, want)
			}
			for _, absent := range tc.absent {
				assert.NotContains(t, packed, absent)
			}
		})
	}
}
