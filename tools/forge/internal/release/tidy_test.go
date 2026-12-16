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
	"strings"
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

func TestRewriteKeepsDirectBlock(t *testing.T) {
	t.Parallel()
	const original = "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/direct v0.1.0\n\texample.com/errors v0.1.0\n)\n\nrequire (\n\texample.com/extra v1.0.0 // indirect\n)\n\nreplace example.com/errors => ../errors\n"
	tests := []struct {
		name     string
		requires map[string]string
		path     string
		version  string
	}{
		{name: "existing direct", requires: map[string]string{"example.com/errors": "v0.2.0"}, path: "example.com/errors", version: "v0.2.0"},
		{name: "other direct", requires: map[string]string{"example.com/direct": "v0.3.0"}, path: "example.com/direct", version: "v0.3.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := RewriteInPlace([]byte(original), tt.requires)
			require.NoError(t, err)
			text := string(got)
			file, err := modfile.Parse("go.mod", got, nil)
			require.NoError(t, err)
			var found *modfile.Require
			for _, req := range file.Require {
				if req.Mod.Path == tt.path {
					found = req
				}
			}
			require.NotNil(t, found)
			assert.Equal(t, tt.version, found.Mod.Version)
			assert.False(t, found.Indirect)
			lineAt := strings.Index(text, tt.path+" "+tt.version)
			require.GreaterOrEqual(t, lineAt, 0)
			line := text[lineAt:]
			end := strings.IndexByte(line, '\n')
			require.GreaterOrEqual(t, end, 0)
			assert.NotContains(t, line[:end], "// indirect")
			assert.Less(t, lineAt, strings.Index(text, "example.com/extra"))
			assert.Contains(t, text, "replace example.com/errors => ../errors")
		})
	}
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

func TestVerifyKeepsAndCommitPaths(t *testing.T) {
	t.Parallel()
	original := []byte("module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.1.0\n\texample.com/keep v0.1.0\n)\n\nreplace example.com/errors => ../errors\n")
	requires := map[string]string{"example.com/errors": "v0.2.0"}
	keeps := []struct {
		name    string
		updated string
		ok      bool
	}{
		{"planned version", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.1.0\n)\n\nreplace example.com/errors => ../errors\n", true},
		{"indirect extra", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.1.0\n\texample.com/extra v1.0.0 // indirect\n)\n\nreplace example.com/errors => ../errors\n", true},
		{"extra direct", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.1.0\n\texample.com/extra v1.0.0\n)\n\nreplace example.com/errors => ../errors\n", false},
		{"changed unrelated", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.2.0\n)\n\nreplace example.com/errors => ../errors\n", false},
		{"became indirect", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0 // indirect\n\texample.com/keep v0.1.0\n)\n\nreplace example.com/errors => ../errors\n", false},
		{"missing replace", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.1.0\n)\n", false},
		{"added replace", "module example.com/app\n\ngo 1.27.0\n\nrequire (\n\texample.com/errors v0.2.0\n\texample.com/keep v0.1.0\n)\n\nreplace example.com/errors => ../errors\n\nreplace example.com/keep => ../keep\n", false},
	}
	for _, tc := range keeps {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := VerifyKeeps([]byte(tc.updated), original, requires)
			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
		})
	}
	require.Error(t, plannedDirect([]byte("module example.com/app\n\ngo 1.27.0\n\nrequire example.com/errors v0.1.0\n"), requires))

	mod := []byte("module example.com/app\n")
	paths := []struct {
		name        string
		sum         string
		missing     bool
		originalMod []byte
		originalSum []byte
		existed     bool
		want        []string
	}{
		{name: "deleted sum", missing: true, originalMod: mod, originalSum: []byte("sum\n"), existed: true, want: []string{filepath.Join("app", "go.sum")}},
		{name: "new sum", sum: "new\n", originalMod: mod, want: []string{filepath.Join("app", "go.sum")}},
		{name: "unchanged sum", sum: "sum\n", originalMod: mod, originalSum: []byte("sum\n"), existed: true},
		{name: "changed module and sum", sum: "other\n", originalMod: []byte("original\n"), originalSum: []byte("sum\n"), existed: true, want: []string{filepath.Join("app", "go.mod"), filepath.Join("app", "go.sum")}},
	}
	for _, tc := range paths {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "app", "go.mod"), string(mod))
			if !tc.missing {
				writeFile(t, filepath.Join(root, "app", "go.sum"), tc.sum)
			}
			got, err := moduleCommitPaths(root, "app", tc.originalMod, tc.originalSum, tc.existed)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestUnreadableSumDoesNotWriteModule(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	original := "module example.com/app\n\ngo 1.27.3\n"
	writeFile(t, filepath.Join(root, "app", "go.mod"), original)
	writeFile(t, filepath.Join(root, "app", "go.sum"), "h1:abc\n")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "module")
	sumPath := filepath.Join(root, "app", "go.sum")
	require.NoError(t, os.Chmod(sumPath, 0))
	t.Cleanup(func() {
		if err := os.Chmod(sumPath, 0o600); err != nil {
			t.Errorf("restore go.sum mode: %v", err)
		}
	})
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	_, err = TidyInPlace(context.Background(), repo, "app", map[string]string{"example.com/errors": "v0.2.0"})
	require.Error(t, err)
	got, err := os.ReadFile(filepath.Join(root, "app", "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, original, string(got))
}

func TestEmptySumIsPreserved(t *testing.T) {
	root := gitRepo(t)
	original := "module example.com/app\n\ngo 1.27.3\n\nrequire example.com/missing v0.1.0\n"
	writeFile(t, filepath.Join(root, "app", "go.mod"), original)
	writeFile(t, filepath.Join(root, "app", "go.sum"), "")
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "module")
	t.Setenv("GOPROXY", "off")
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	_, err = TidyInPlace(context.Background(), repo, "app", map[string]string{"example.com/missing": "v0.2.0"})
	require.Error(t, err)
	got, err := os.ReadFile(filepath.Join(root, "app", "go.mod"))
	require.NoError(t, err)
	assert.Equal(t, original, string(got))
	sum, err := os.ReadFile(filepath.Join(root, "app", "go.sum"))
	require.NoError(t, err)
	assert.Empty(t, sum)
}

func TestWriteFileFailureRestores(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	original := []byte("module example.com/app\n\ngo 1.27.3\n")
	modPath := filepath.Join(root, "app", "go.mod")
	writeFile(t, modPath, string(original))
	gitAdd(t, root, "add", ".")
	gitAdd(t, root, "commit", "-m", "module")
	require.NoError(t, os.Chmod(modPath, 0o400))
	t.Cleanup(func() {
		if err := os.Chmod(modPath, 0o600); err != nil {
			t.Errorf("restore go.mod mode: %v", err)
		}
	})
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	_, err = TidyInPlace(context.Background(), repo, "app", map[string]string{"example.com/errors": "v0.2.0"})
	require.Error(t, err)
	group, ok := err.(interface{ Unwrap() []error })
	require.True(t, ok)
	assert.Len(t, group.Unwrap(), 2)
	got, readErr := os.ReadFile(modPath)
	require.NoError(t, readErr)
	assert.Equal(t, original, got)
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
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Forge",
		"GIT_AUTHOR_EMAIL=forge@example.com",
		"GIT_COMMITTER_NAME=Forge",
		"GIT_COMMITTER_EMAIL=forge@example.com",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
}
