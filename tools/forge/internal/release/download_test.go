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

//nolint:gosec // G302,G304: the test writes an executable fake go and a local module zip.
package release

import (
	"archive/zip"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExecGoKeepsProxyError(t *testing.T) {
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "go"), "#!/bin/sh\ncase \"${FORGE_TEST_GO_MODE:-}\" in\njson)\n  printf '%s\\n' '{\"Path\":\"example.com/m\",\"Version\":\"v0.0.1\",\"Error\":\"missing from the proxy\"}'\n  echo stderr-ignored >&2\n  exit 1\n  ;;\nbad)\n  printf '%s\\n' 'not-json'\n  echo 'useful stderr' >&2\n  exit 1\n  ;;\nokexit)\n  printf '%s\\n' '{\"Path\":\"example.com/m\",\"Version\":\"v0.0.1\"}'\n  echo 'still failed' >&2\n  exit 1\n  ;;\nesac\necho unexpected >&2\nexit 1\n")
	require.NoError(t, os.Chmod(filepath.Join(bin, "go"), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		mode, want, absent string
	}{
		{"json", "missing from the proxy", "stderr-ignored"},
		{"bad", "useful stderr", ""},
		{"okexit", "still failed", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("FORGE_TEST_GO_MODE", tc.mode)
			_, err := execGo(context.Background(), []string{"mod", "download", "-modcacherw", "-json", "example.com/m@v0.0.1"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			if tc.absent != "" {
				assert.NotContains(t, err.Error(), tc.absent)
			}
			var exit *exec.ExitError
			require.ErrorAs(t, err, &exit)
		})
	}
}

func TestDownloadCancelKeepsExitError(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 1")
	runErr := cmd.Run()
	require.Error(t, runErr)
	ctx, cancel := context.WithCancel(context.Background())
	err := download(ctx, "rivaas.dev/errors", "v0.8.0", func(context.Context, []string) ([]byte, error) {
		cancel()
		return nil, fmt.Errorf("go mod download: %w: missing from the proxy", runErr)
	}, 2, time.Hour)
	require.ErrorIs(t, err, context.Canceled)
	assert.Contains(t, err.Error(), "missing from the proxy")
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
}

func TestLocalProxyCacheIsRemovable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove a read-only module cache")
	}
	proxy := t.TempDir()
	const module = "example.com/forgeprobe"
	const version = "v0.0.1"
	writeModuleProxy(t, proxy, module, version)
	cache, err := os.MkdirTemp("", "forge-test-cache-")
	require.NoError(t, err)
	t.Cleanup(func() {
		if rmErr := os.RemoveAll(cache); rmErr != nil {
			t.Errorf("cleanup cache: %v", rmErr)
		}
	})
	cmd := exec.Command("go", "mod", "download", "-modcacherw", "-json", module+"@"+version)
	cmd.Env = append(os.Environ(),
		"GOWORK=off",
		"GOPROXY=file://"+proxy,
		"GOSUMDB=off",
		"GOMODCACHE="+cache,
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	assert.Contains(t, string(out), module)
	writable := false
	walkErr := filepath.Walk(cache, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() && info.Mode().Perm()&0o200 != 0 {
			writable = true
		}
		return nil
	})
	require.NoError(t, walkErr)
	assert.True(t, writable)
	require.NoError(t, os.RemoveAll(cache))
}

func writeModuleProxy(t *testing.T, proxy, module, version string) {
	t.Helper()
	dir := filepath.Join(proxy, module, "@v")
	require.NoError(t, os.MkdirAll(dir, 0o750))
	mod := "module " + module + "\n\ngo 1.27.0\n"
	writeFile(t, filepath.Join(dir, version+".mod"), mod)
	writeFile(t, filepath.Join(dir, version+".info"), `{"Version":"`+version+`","Time":"2026-01-02T15:04:05Z"}`+"\n")
	zipPath := filepath.Join(dir, version+".zip")
	f, err := os.Create(zipPath)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	entry, err := zw.Create(module + "@" + version + "/go.mod")
	require.NoError(t, err)
	_, err = entry.Write([]byte(mod))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}
