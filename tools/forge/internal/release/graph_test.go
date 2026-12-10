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

func TestOrderDependenciesFirst(t *testing.T) {
	t.Parallel()
	order, err := Build(
		[]Module{{Path: "rivaas.dev/app", Dir: "app"}, {Path: "rivaas.dev/errors", Dir: "errors"}},
		map[string][]string{"rivaas.dev/app": {"rivaas.dev/errors"}},
	)
	require.NoError(t, err)
	assert.Less(t, indexOf(order, "rivaas.dev/errors"), indexOf(order, "rivaas.dev/app"))
}

func TestReplaceIsNotAnEdge(t *testing.T) {
	t.Parallel()
	order, err := Build(
		[]Module{{Path: "rivaas.dev/app", Dir: "app"}, {Path: "rivaas.dev/requestid", Dir: "requestid"}},
		nil,
	)
	require.NoError(t, err)
	set := ReleaseSet(order, map[string]bool{"rivaas.dev/app": true}, nil)
	assert.Equal(t, []string{"rivaas.dev/app"}, set)
}

func TestCycle(t *testing.T) {
	t.Parallel()
	_, err := Build(
		[]Module{{Path: "a", Dir: "a"}, {Path: "b", Dir: "b"}},
		map[string][]string{"a": {"b"}, "b": {"a"}},
	)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Contains(t, err.Error(), "cycle")
}

func indexOf(list []string, want string) int {
	for i, item := range list {
		if item == want {
			return i
		}
	}

	return -1
}
