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

func TestLatestStable(t *testing.T) {
	t.Parallel()
	got, ok := LatestStable([]string{"errors/v0.7.1", "errors/v0.8.0-rc.1", "errors/v0.2.0"}, "errors")
	assert.True(t, ok)
	assert.Equal(t, "v0.7.1", got)
}
