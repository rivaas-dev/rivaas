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

func TestReleaseSetShapes(t *testing.T) {
	t.Parallel()
	binding := "rivaas.dev/binding"
	router := "rivaas.dev/router"
	validation := "rivaas.dev/validation"
	app := "rivaas.dev/app"
	recovery := "rivaas.dev/middleware/recovery"
	other := "rivaas.dev/logging"
	mods := []Module{
		{Path: binding, Dir: "binding"},
		{Path: router, Dir: "router"},
		{Path: validation, Dir: "validation"},
		{Path: recovery, Dir: "middleware/recovery"},
		{Path: app, Dir: "app"},
		{Path: other, Dir: "logging"},
	}
	requires := map[string][]string{
		recovery: {router},
		app:      {binding, router, validation, recovery},
	}
	order, err := Build(mods, requires)
	require.NoError(t, err)
	edges := map[string][]string{
		binding:    {app},
		router:     {recovery, app},
		validation: {app},
		recovery:   {app},
	}
	set := ReleaseSet(order, map[string]bool{binding: true, router: true}, edges)
	assert.Equal(t, []string{binding, router, recovery, app}, set)
	assert.NotContains(t, set, other)
	assert.NotContains(t, set, validation)

	chainOrder, err := Build(
		[]Module{{Path: "a", Dir: "a"}, {Path: "b", Dir: "b"}, {Path: "c", Dir: "c"}},
		map[string][]string{"b": {"a"}, "c": {"b"}},
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, chainOrder)

	files := map[string]ModuleFile{
		binding: {Path: binding, Dir: "binding"},
		router:  {Path: router, Dir: "router"},
		app: {
			Path: app, Dir: "app", Direct: []string{binding, router, other},
			Requires: map[string]string{binding: "v0.9.0", router: "v0.15.0", other: "v0.1.0"},
		},
	}
	selected := map[string]string{binding: "v0.9.1", router: "v0.15.0", app: "v0.13.0"}
	planned, err := plannedModules([]string{binding, router, app}, files, selected)
	require.NoError(t, err)
	var commits int
	for _, mod := range planned {
		if mod.NeedsCommit {
			commits++
			assert.Equal(t, map[string]string{binding: "v0.9.1"}, mod.Requires)
		}
	}
	assert.Equal(t, 1, commits)
}

func indexOf(list []string, want string) int {
	for i, item := range list {
		if item == want {
			return i
		}
	}

	return -1
}
