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
