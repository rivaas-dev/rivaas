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
	assert.Equal(t, "Patch   v0.9.1", versionChoice{Kind: "patch", Version: "v0.9.1"}.String())
	assert.Equal(t, "Minor   v0.10.0", versionChoice{Kind: "minor", Version: "v0.10.0"}.String())
	assert.Equal(t, "Major   v1.0.0", versionChoice{Kind: "major", Version: "v1.0.0"}.String())
	assert.Equal(t, "Custom", versionChoice{Kind: "custom"}.String())
}

func TestPreviousProjectUsesDates(t *testing.T) {
	t.Parallel()
	tags := []string{"release-2026.9.1", "release-2026.12.2", "release-2026.12.10", "release-2026.12.10.1"}
	assert.Equal(t, "release-2026.12.10.1", previousProject(tags, "release-2026.12.11"))
	assert.Equal(t, "release-2026.12.10", previousProject(tags, "release-2026.12.10.1"))
	assert.Equal(t, "release-2026.9.1", previousProject([]string{"release-2026.9.1", "release-2026.12.1"}, "release-2026.12.1"))
}

func TestLatestStable(t *testing.T) {
	t.Parallel()
	got, ok := LatestStable([]string{"errors/v0.7.1", "errors/v0.8.0-rc.1", "errors/v0.2.0"}, "errors")
	assert.True(t, ok)
	assert.Equal(t, "v0.7.1", got)
}
