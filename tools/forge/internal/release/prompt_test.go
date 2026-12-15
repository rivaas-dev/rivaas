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
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"nabat.dev/nabat"
	"nabat.dev/nabat/nabattest"
)

func TestVersionNoteKeepsCommitTextLiteral(t *testing.T) {
	t.Parallel()

	title, body := versionNote("binding", "v0.9.0", []string{
		"binding: fix option_handling and *bold* `code`",
		"binding: explain the change\n\n- keep option_handling\n- cover the empty body",
	}, []string{"config_v0.7.0"}, 1, 4)
	assert.Equal(t, "binding · v0.9.0    1 / 4", title)
	assert.Contains(t, body, "2 unreleased commits")
	assert.NotContains(t, body, "commits:")
	assert.Contains(t, body, "• fix option\\_handling and \\*bold\\* \\`code\\`")
	assert.Contains(t, body, "• explain the change\n  - keep option\\_handling\n  - cover the empty body")
	assert.Contains(t, body, `config\_v0.7.0`)
	assert.Contains(t, body, "internal dependencies")

	initialTitle, initialBody := versionNote("binding", "", nil, nil, 1, 1)
	assert.Equal(t, "binding · initial release    1 / 1", initialTitle)
	assert.Contains(t, initialBody, "no commits yet")

	noneTitle, noneBody := versionNote("binding", "v0.9.0", nil, nil, 2, 4)
	assert.Equal(t, "binding · v0.9.0    2 / 4", noneTitle)
	assert.Contains(t, noneBody, "No unreleased commits.")

	many := make([]string, 0, 12)
	for i := 1; i <= 12; i++ {
		many = append(many, fmt.Sprintf("binding: commit %d keeps the subject", i))
	}
	_, manyBody := versionNote("binding", "v0.9.0", many, nil, 4, 4)
	assert.Contains(t, manyBody, "12 unreleased commits")
	assert.Contains(t, manyBody, "• commit 1 keeps the subject")
	assert.Contains(t, manyBody, "• commit 12 keeps the subject")
	assert.Equal(t, "1 module version selected", countNoun(1, "module version selected", "module versions selected"))
	assert.Equal(t, "4 module versions selected", countNoun(4, "module version selected", "module versions selected"))
}

func TestChooseVersionMinorWithoutTerminal(t *testing.T) {
	t.Parallel()

	streams, _, out, errOut := nabattest.NewIO()
	var got string
	app := nabat.MustNew("forge",
		nabat.WithIO(streams),
		nabat.WithCommand("release", nabat.WithRun(func(c *nabat.Context) error {
			version, _, err := chooseVersion(c, "binding", "rivaas.dev/binding", "v0.9.0", []string{"binding: fix option_handling"}, nil, 1, 1)
			got = version

			return err
		})),
	)
	require.NoError(t, nabattest.Run(t, app, []string{"release"}))
	assert.Equal(t, "v0.10.0", got)
	assert.Contains(t, errOut.String(), "binding  v0.9.0 → v0.10.0   minor")
	assert.NotContains(t, out.String(), "unreleased commits")
	assert.NotContains(t, out.String(), "option_handling")
}
