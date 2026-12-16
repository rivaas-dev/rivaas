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
	assert.Contains(t, text, "Only a breaking item is an object.")
}

func TestHighlightsPromptUsesModuleNotes(t *testing.T) {
	t.Parallel()

	text := HighlightsPrompt("RIVAAS_DATA_test", []ModelModule{{
		Name: "app",
		Changes: ModelChanges{
			Features: []string{"Add a sentinel for a missing field"},
		},
	}})
	assert.Contains(t, text, "features: Add a sentinel for a missing field")
	assert.NotContains(t, text, "diff:")
	assert.Contains(t, text, "highlights")
}

func TestParseModule(t *testing.T) {
	t.Parallel()
	full := moduleObject("app", `"features": ["Add a sentinel for a missing field"]`)
	want := ModelModule{
		Name: "app",
		Changes: ModelChanges{
			Breaking:      []Breaking{},
			Features:      []string{"Add a sentinel for a missing field"},
			Enhancements:  []string{},
			Fixed:         []string{},
			Documentation: []string{},
			Dependencies:  []string{},
		},
	}
	for _, tc := range []struct {
		name, raw string
	}{
		{"features", full},
		{"omitted category", strings.Replace(full, `"fixed": [],`, "", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseModule(tc.raw, "app", nil)
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestParseModulePullNumbers(t *testing.T) {
	t.Parallel()
	raw := moduleObject("app", `"features": ["See #12"]`)
	for _, tc := range []struct {
		name  string
		pulls map[int]bool
		fail  bool
	}{
		{"missing", nil, true},
		{"listed", map[int]bool{12: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseModule(raw, "app", tc.pulls)
			if tc.fail {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestParseHighlights(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		raw   string
		pulls map[int]bool
		want  []Highlight
		fail  bool
	}{
		{
			name: "usage example",
			raw:  `{"highlights":[{"title":"Missing field","body":"A new sentinel reports a missing field","code":"errors.ErrMissing"}]}`,
			want: []Highlight{{Title: "Missing field", Body: "A new sentinel reports a missing field", Code: "errors.ErrMissing"}},
		},
		{
			name: "unknown pull",
			raw:  `{"highlights":[{"title":"Pull","body":"See #12"}]}`,
			fail: true,
		},
		{
			name:  "known pull",
			raw:   `{"highlights":[{"title":"Pull","body":"See #12"}]}`,
			pulls: map[int]bool{12: true},
			want:  []Highlight{{Title: "Pull", Body: "See #12"}},
		},
		{
			name: "newline in body",
			raw:  `{"highlights":[{"title":"Broken","body":"one\ntwo"}]}`,
			fail: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseHighlights(tc.raw, tc.pulls)
			if tc.fail {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCollapseKeepsBreakingAndDropsDirectiveNotes(t *testing.T) {
	t.Parallel()
	raw := `{
		"name": "app",
		"changes": {
			"breaking": [{"body": "BindStrict was removed.", "code": "binding.Bind()"}],
			"features": ["` + "`BindStrict`" + ` was removed."],
			"enhancements": [],
			"fixed": [],
			"documentation": [],
			"dependencies": ["The module requires Go 1.27.", "Update binding to v0.9.1."]
		}
	}`
	mod, err := ParseModule(raw, "app", nil)
	require.NoError(t, err)
	assert.Equal(t, []Breaking{{Body: "BindStrict was removed.", Code: "binding.Bind()"}}, mod.Changes.Breaking)
	assert.Empty(t, mod.Changes.Features)
	assert.Equal(t, []string{"Update binding to v0.9.1."}, mod.Changes.Dependencies)

	kept := DropCopiedHighlights([]Highlight{
		{Title: "Binding", Body: "`BindStrict` was removed."},
		{Title: "Bind", Body: "Context bind methods replace BindStrict."},
	}, []ModelModule{mod})
	assert.Equal(t, []Highlight{{Title: "Bind", Body: "Context bind methods replace BindStrict."}}, kept)
}

func TestParseModuleRejectsExtraFields(t *testing.T) {
	t.Parallel()
	body := `"changes":{"breaking":[],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}`
	for _, tc := range []struct {
		name, module, raw string
	}{
		{"flat breaking", "openapi", `{"name":"openapi","breaking":["Operation was renamed."]}`},
		{"string breaking", "openapi", `{"name":"openapi","changes":{"breaking":["Operation was renamed."],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}}`},
		{"object dependency", "openapi", `{"name":"openapi","changes":{"breaking":[],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[{"body":"Require errors v0.8.0."}]}}`},
		{"migration", "openapi", `{"name":"openapi",` + body + `,"migration":["Do this."]}`},
		{"version", "openapi", `{"name":"openapi","version":"v0.22.0",` + body + `}`},
		{"previous", "openapi", `{"name":"openapi","previous":"v0.21.0",` + body + `}`},
		{"summary", "openapi", `{"name":"openapi","summary":"no",` + body + `}`},
		{"contributor", "app", `{"name":"app","changes":{"breaking":[],"features":["Add a sentinel @ada"],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}}`},
		{"wrong name", "errors", moduleObject("app", "")},
		{"breaking newline", "openapi", `{"name":"openapi","changes":{"breaking":[{"body":"one\ntwo"}],"features":[],"enhancements":[],"fixed":[],"documentation":[],"dependencies":[]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ParseModule(tc.raw, tc.module, nil)
			require.Error(t, err)
		})
	}
}

func moduleObject(name, extra string) string {
	features := `"features": []`
	if extra != "" {
		features = extra
	}
	return `{
		"name": "` + name + `",
		"changes": {
			"breaking": [],
			` + features + `,
			"enhancements": [],
			"fixed": [],
			"documentation": [],
			"dependencies": []
		}
	}`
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
