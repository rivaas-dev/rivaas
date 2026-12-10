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

//nolint:gosec // G204,G304: the test builds a temp git repository.
package release

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"

	"rivaas.dev/tools/forge/internal/git"
)

func TestSiblingReplace(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.work"), "go 1.27.3\n\nuse ./app\nuse ./errors\n")
	writeFile(t, filepath.Join(root, "errors", "go.mod"), "module example.com/errors\n\ngo 1.27.3\n")
	original := "module example.com/app\n\ngo 1.27.3\n\nrequire example.com/errors v0.1.0\n\nreplace example.com/errors => ../errors\n"
	writeFile(t, filepath.Join(root, "app", "go.mod"), original)
	parent, err := PrepareValidation(filepath.Join(root, "app"), map[string]string{"example.com/errors": "v0.2.0"})
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, os.RemoveAll(parent))
	})
	copied, err := os.ReadFile(filepath.Join(parent, "app", "go.mod"))
	require.NoError(t, err)
	assert.NotContains(t, string(copied), "../errors")
	assert.Contains(t, string(copied), "v0.2.0")
	still, err := os.ReadFile(filepath.Join(root, "app", "go.mod"))
	require.NoError(t, err)
	assert.Contains(t, string(still), "../errors")
}

func TestTidyKeepsRequireAndReplace(t *testing.T) {
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "go.work"), "go 1.27.3\n\nuse ./app\nuse ./errors\n")
	writeFile(t, filepath.Join(root, "errors", "go.mod"), "module example.com/errors\n\ngo 1.27.3\n")
	writeFile(t, filepath.Join(root, "errors", "errors.go"), "package errors\n")
	writeFile(t, filepath.Join(root, "app", "go.mod"), "module example.com/app\n\ngo 1.27.3\n\nrequire example.com/errors v0.1.0\n\nreplace example.com/errors => ../errors\n")
	writeFile(t, filepath.Join(root, "app", "app.go"), "package app\n\nimport _ \"example.com/errors\"\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "base")
	t.Setenv("GOPROXY", "off")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	_, err = TidyInPlace(context.Background(), repo, "app", map[string]string{"example.com/errors": "v0.2.0"})
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(root, "app", "go.mod"))
	require.NoError(t, err)
	file, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	var version string
	for _, req := range file.Require {
		if req.Mod.Path == "example.com/errors" {
			version = req.Mod.Version
		}
	}
	assert.Equal(t, "v0.2.0", version)
	require.NotEmpty(t, file.Replace)
	assert.Equal(t, "../errors", file.Replace[0].New.Path)
}

func TestCommitPathsAreModuleFiles(t *testing.T) {
	t.Parallel()
	err := onlyModuleFiles([]git.Change{{Path: "app/main.go", Kind: "modified"}}, []string{"app/go.mod"})
	require.Error(t, err)
	err = onlyModuleFiles([]git.Change{{Path: "app/go.mod", Kind: "modified"}, {Path: "app/go.sum", Kind: "modified"}}, []string{"app/go.mod", "app/go.sum"})
	require.NoError(t, err)
}

func TestDeclineRestores(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	modPath := filepath.Join(dir, "go.mod")
	sumPath := filepath.Join(dir, "go.sum")
	original := []byte("module example.com/app\n")
	require.NoError(t, os.WriteFile(modPath, []byte("changed\n"), 0o600))
	require.NoError(t, os.WriteFile(sumPath, []byte("created\n"), 0o600))
	require.NoError(t, Restore(modPath, original, sumPath, nil, false))
	got, err := os.ReadFile(modPath)
	require.NoError(t, err)
	assert.Equal(t, original, got)
	_, err = os.Stat(sumPath)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestDirtyStopsBeforeFetch(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	writeFile(t, filepath.Join(root, "dirty.txt"), "x")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	err = Preflight(context.Background(), repo)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Contains(t, err.Error(), "uncommitted")
	assert.Contains(t, err.Error(), "nothing was fetched")
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
}

func gitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitAdd(t, dir, "init", "-b", "main")
	writeFile(t, filepath.Join(dir, "README"), "a\n")
	gitAdd(t, dir, "add", ".")
	gitAdd(t, dir, "commit", "-m", "base")

	return dir
}

func gitAdd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Forge",
		"GIT_AUTHOR_EMAIL=forge@example.com",
		"GIT_COMMITTER_NAME=Forge",
		"GIT_COMMITTER_EMAIL=forge@example.com",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
