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
	"testing"

	"github.com/Masterminds/semver/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCustomRejectsPseudo(t *testing.T) {
	t.Parallel()
	_, err := ValidateCustom("v0.0.0-20261210120000-abcdefabcdef", "", "rivaas.dev/errors")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "pseudo-version")
}

func TestCustomRejectsMajorWithoutSuffix(t *testing.T) {
	t.Parallel()
	_, err := ValidateCustom("2.0.0", "v1.0.0", "rivaas.dev/errors")
	require.Error(t, err)
}

func TestCandidates(t *testing.T) {
	t.Parallel()
	patch, minor, major, err := Candidates("v0.7.1")
	require.NoError(t, err)
	assert.Equal(t, "v0.7.2", patch)
	assert.Equal(t, "v0.8.0", minor)
	assert.Equal(t, "v1.0.0", major)
}

func TestRequireDirectionAndPlannedModules(t *testing.T) {
	t.Parallel()
	app := "rivaas.dev/app"
	dep := "rivaas.dev/binding"
	cases := []struct {
		name, current, next string
		want                map[string]string
		commit              bool
		code                int
		invalid             bool
		text                []string
	}{
		{name: "upgrade", current: "v0.9.0", next: "v0.9.1", want: map[string]string{dep: "v0.9.1"}, commit: true},
		{name: "unchanged", current: "v0.9.0", next: "v0.9.0", want: map[string]string{}},
		{name: "downgrade", current: "v0.9.2", next: "v0.9.1", code: 3, text: []string{"v0.9.2", "v0.9.1"}},
		{name: "invalid", current: "nope", next: "v0.9.1", code: 3, invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]ModuleFile{app: {
				Path: app, Dir: "app", Direct: []string{dep},
				Requires: map[string]string{dep: tc.current},
			}}
			planned, err := plannedModules([]string{app}, files, map[string]string{app: "v0.10.0", dep: tc.next})
			if tc.code != 0 {
				var exit *ExitError
				require.ErrorAs(t, err, &exit)
				assert.Equal(t, tc.code, exit.Code)
				for _, text := range tc.text {
					assert.Contains(t, err.Error(), text)
				}
				if tc.invalid {
					assert.ErrorIs(t, err, semver.ErrInvalidSemVer)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, planned[0].Requires)
			assert.Equal(t, tc.commit, planned[0].NeedsCommit)
		})
	}
}

func TestOfferedSkipsMajorWithoutSuffix(t *testing.T) {
	t.Parallel()
	got, err := Offered("v1.2.3", "rivaas.dev/errors")
	require.NoError(t, err)
	var kinds []string
	for _, item := range got {
		kinds = append(kinds, item.Kind)
		_, err = ValidateCustom(item.Version, "v1.2.3", "rivaas.dev/errors")
		require.NoError(t, err)
	}
	assert.Equal(t, []string{"patch", "minor"}, kinds)
	assert.NotContains(t, kinds, "major")
}

func TestOfferedKeepsFirstMajor(t *testing.T) {
	t.Parallel()
	got, err := Offered("v0.9.0", "rivaas.dev/binding")
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", got[2].Version)
	assert.Equal(t, "major", got[2].Kind)
}

func TestVersionMenuLabels(t *testing.T) {
	t.Parallel()
	cases := []struct {
		choice versionChoice
		want   string
	}{
		{versionChoice{Kind: "patch", Version: "v0.9.1"}, "Patch   v0.9.1"},
		{versionChoice{Kind: "minor", Version: "v0.10.0"}, "Minor   v0.10.0"},
		{versionChoice{Kind: "major", Version: "v1.0.0"}, "Major   v1.0.0"},
		{versionChoice{Kind: "custom"}, "Custom"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, tc.choice.String())
	}
}

func TestPreviousProjectUsesDates(t *testing.T) {
	t.Parallel()
	tags := []string{"release-2026.9.1", "release-2026.12.2", "release-2026.12.10", "release-2026.12.10.1"}
	cases := []struct {
		tags []string
		next string
		want string
	}{
		{tags, "release-2026.12.11", "release-2026.12.10.1"},
		{tags, "release-2026.12.10.1", "release-2026.12.10"},
		{[]string{"release-2026.9.1", "release-2026.12.1"}, "release-2026.12.1", "release-2026.9.1"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, previousProject(tc.tags, tc.next))
	}
}

func TestLatestStable(t *testing.T) {
	t.Parallel()
	got, ok := LatestStable([]string{"errors/v0.7.1", "errors/v0.8.0-rc.1", "errors/v0.2.0"}, "errors")
	assert.True(t, ok)
	assert.Equal(t, "v0.7.1", got)
}
