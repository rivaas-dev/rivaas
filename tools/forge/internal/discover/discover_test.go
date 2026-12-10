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

package discover_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rivaas.dev/tools/forge/internal/discover"
	"rivaas.dev/tools/forge/internal/git"
)

func TestPublishableAndCategory(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "errors/go.mod", "module example.com/errors\n\ngo 1.27.0\n")
	write(t, root, "app/go.mod", "module example.com/app\n\ngo 1.27.0\n")
	write(t, root, "app/examples/go.mod", "module example.com/app/examples\n\ngo 1.27.0\n")
	write(t, root, "middleware/bodylimit/go.mod", "module example.com/bodylimit\n\ngo 1.27.0\n")
	write(t, root, "tools/forge/go.mod", "module example.com/forge\n\ngo 1.27.0\n")
	mods, err := discover.Publishable(root, []string{"router/go.mod"})
	require.NoError(t, err)
	assert.Equal(t, []string{"app", "errors", "middleware/bodylimit", "router"}, mods)

	tests := []struct {
		name, path, want string
	}{
		{name: "example belongs to its parent", path: "app/examples/blog.go", want: "app"},
		{name: "nested module", path: "middleware/bodylimit/limit.go", want: "middleware/bodylimit"},
		{name: "path outside a module", path: "nix/flake.nix", want: "contrib"},
		{name: "tools belong to contrib", path: "tools/forge/main.go", want: "contrib"},
		{name: "deleted module", path: "router/router.go", want: "router"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, discover.Category(tt.path, mods))
		})
	}
}

func TestSummaries(t *testing.T) {
	t.Parallel()
	mods := []string{"app", "errors"}
	sums := discover.Summaries([]git.Change{
		{XY: "M ", Path: "errors/errors.go", Kind: "staged"},
		{XY: " M", Path: "app/main.go", Kind: "unstaged"},
		{XY: "??", Path: "keep.txt", Kind: "untracked"},
		{XY: "AD", Path: "errors/skip.go", Kind: "skip"},
	}, mods)
	require.Len(t, sums, 3)
	assert.Equal(t, "app", sums[0].Name)
	assert.Equal(t, 1, sums[0].Modified)
	assert.Equal(t, "errors", sums[1].Name)
	assert.Equal(t, 1, sums[1].Staged)
	assert.Equal(t, "contrib", sums[2].Name)
	assert.Equal(t, 1, sums[2].Untracked)
}

func TestPrepared(t *testing.T) {
	t.Parallel()
	one := `{"issues":{"1":{"plans":[{"id":"p","branch":"issue/1-a","modules":["errors"]}]}}}`
	several := `{"issues":{"1":{"plans":[{"id":"p","branch":"issue/1-a","modules":["errors","app"]}]}}}`
	plans := `{"issues":{"1":{"plans":[
		{"id":"a","branch":"issue/1-a","modules":["errors"]},
		{"id":"b","branch":"issue/1-a","modules":["errors"]}
	]}}}`
	ready := []struct {
		name, body, branch, module string
		active                     bool
	}{
		{name: "one module", body: one, branch: "issue/1-a", module: "errors", active: true},
		{name: "unknown branch", body: one, branch: "main"},
	}
	for _, tt := range ready {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mod, refuse, active := discover.Prepared([]byte(tt.body), tt.branch)
			assert.Equal(t, tt.active, active)
			assert.Equal(t, tt.module, mod)
			assert.NoError(t, refuse)
		})
	}

	refused := []struct {
		name, body, branch, wantErr string
	}{
		{
			name:    "several modules",
			body:    several,
			branch:  "issue/1-a",
			wantErr: "Branch issue/1-a does not map to one module. No commit was created.",
		},
		{
			name:    "several plans",
			body:    plans,
			branch:  "issue/1-a",
			wantErr: "Branch issue/1-a is recorded under more than one plan. No commit was created.",
		},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mod, refuse, active := discover.Prepared([]byte(tt.body), tt.branch)
			assert.True(t, active)
			assert.Empty(t, mod)
			assert.EqualError(t, refuse, tt.wantErr)
		})
	}
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}
