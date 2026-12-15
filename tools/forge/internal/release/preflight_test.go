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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rivaas.dev/tools/forge/internal/git"
)

func TestPublishRemoteRejectsBarePath(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	bare := t.TempDir()
	gitAdd(t, bare, "init", "--bare", "-b", "main")
	gitAdd(t, root, "remote", "add", "origin", bare)
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	text, err := repo.Remotes(context.Background())
	require.NoError(t, err)
	assert.Contains(t, text, bare)
	assert.NotContains(t, text, "github.com")
	_, err = PublishRemote(context.Background(), repo)
	var exit *ExitError
	require.ErrorAs(t, err, &exit)
	assert.Equal(t, 3, exit.Code)
	assert.Contains(t, err.Error(), "no ssh remote for rivaas-dev/rivaas")
}

func TestPublishRemoteAcceptsSSHForms(t *testing.T) {
	t.Parallel()
	for _, url := range []string{
		"git@github.com:rivaas-dev/rivaas",
		"git@github.com:rivaas-dev/rivaas.git",
		"ssh://git@github.com/rivaas-dev/rivaas",
		"ssh://git@github.com/rivaas-dev/rivaas.git",
	} {
		t.Run(url, func(t *testing.T) {
			t.Parallel()
			root := gitRepo(t)
			gitAdd(t, root, "remote", "add", "origin", url)
			before := remoteText(t, root)
			repo, err := git.Open(context.Background(), root)
			require.NoError(t, err)
			name, err := PublishRemote(context.Background(), repo)
			require.NoError(t, err)
			assert.Equal(t, "origin", name)
			assert.Equal(t, before, remoteText(t, root))
		})
	}
}

func TestPublishRemotePrefersUpstream(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	url := "git@github.com:rivaas-dev/rivaas.git"
	gitAdd(t, root, "remote", "add", "origin", url)
	gitAdd(t, root, "remote", "add", "upstream", url)
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	name, err := PublishRemote(context.Background(), repo)
	require.NoError(t, err)
	assert.Equal(t, "upstream", name)
}

func TestPublishRemoteRejectsPushURLs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, fetch, push string
		add               bool
	}{
		{"fork push", "git@github.com:rivaas-dev/rivaas.git", "git@github.com:fork/rivaas.git", false},
		{"one bad url", "ssh://git@github.com/rivaas-dev/rivaas.git", "https://github.com/rivaas-dev/rivaas.git", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := gitRepo(t)
			gitAdd(t, root, "remote", "add", "origin", tc.fetch)
			if tc.add {
				gitAdd(t, root, "remote", "set-url", "--add", "--push", "origin", tc.push)
			} else {
				gitAdd(t, root, "remote", "set-url", "--push", "origin", tc.push)
			}
			before := remoteText(t, root)
			repo, err := git.Open(context.Background(), root)
			require.NoError(t, err)
			_, err = PublishRemote(context.Background(), repo)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "no ssh remote for rivaas-dev/rivaas")
			assert.Equal(t, before, remoteText(t, root))
			assert.Contains(t, before, tc.fetch)
			assert.Contains(t, before, tc.push)
		})
	}
}

func TestConfirmRemoteFailsClosed(t *testing.T) {
	t.Parallel()
	root := gitRepo(t)
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	before := remoteText(t, root)
	err = ConfirmRemote(context.Background(), repo, "origin")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "is not an ssh remote")
	assert.Equal(t, before, remoteText(t, root))
}

func remoteText(t *testing.T, root string) string {
	t.Helper()
	repo, err := git.Open(context.Background(), root)
	require.NoError(t, err)
	text, err := repo.Remotes(context.Background())
	require.NoError(t, err)
	return text
}
