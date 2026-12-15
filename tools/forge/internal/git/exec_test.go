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

//nolint:gosec // G204,G306: the test runs git and a short-lived stand-in executable.
package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExecJoinsCancelAndExit(t *testing.T) {
	dir := t.TempDir()
	init := exec.Command("git", "init", "-b", "main", dir)
	init.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Forge",
		"GIT_AUTHOR_EMAIL=forge@example.com",
		"GIT_COMMITTER_NAME=Forge",
		"GIT_COMMITTER_EMAIL=forge@example.com",
	)
	out, err := init.CombinedOutput()
	require.NoError(t, err, string(out))
	repo, err := Open(context.Background(), dir)
	require.NoError(t, err)

	// A stand-in git sleeps until the context kills it. Stdin stays nil so
	// Wait is not blocked on an open pipe after the process dies.
	script := filepath.Join(t.TempDir(), "git")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\nsleep 30\nexit 1\n"), 0o755))
	repo.bin = script

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	_, _, err = repo.exec(ctx, nil, "status")
	require.ErrorIs(t, err, context.Canceled)
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
}
