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

package commit_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"rivaas.dev/tools/forge/internal/commit"
)

func TestValidateSubject(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name, subject string
	}{
		{name: "fix", subject: "fix nil context in Store.Close"},
		{name: "refactor", subject: "refactor request validation"},
		{name: "add", subject: "add configurable timeout"},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.NoError(t, commit.ValidateSubject(tt.subject))
		})
	}

	invalid := []struct {
		name, subject, want string
	}{
		{name: "bare type", subject: "fix:", want: "type or scope prefix"},
		{name: "bare type with no text", subject: "refactor:", want: "type or scope prefix"},
		{name: "conventional scope", subject: "feat(router): add route matching", want: "type or scope prefix"},
		{name: "scope already present", subject: "router: improve route matching", want: "type or scope prefix"},
		{name: "too long", subject: strings.Repeat("a", 51), want: "longer than 50"},
		{name: "trailing period", subject: "add a trailing period.", want: "end with a period"},
		{name: "emoji", subject: "add an emoji \U0001F600", want: "emoji"},
		{name: "em dash", subject: "add an em dash \u2014 here", want: "dash"},
		{name: "capital letter", subject: "Added support for timeouts", want: "lowercase letter"},
		{name: "verb outside the list", subject: "replace the release script", want: "must start with add"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.ErrorContains(t, commit.ValidateSubject(tt.subject), tt.want)
		})
	}
}

func TestValidateEdited(t *testing.T) {
	t.Parallel()
	valid := []struct {
		name, scope, text string
	}{
		{name: "subject", scope: "errors", text: "errors: fix nil context"},
		{name: "subject and body", scope: "errors", text: "errors: fix nil context\n\n- check the argument"},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.NoError(t, commit.ValidateEdited(tt.scope, tt.text, 1))
		})
	}

	invalid := []struct {
		name, scope, text, want string
		files                   int
	}{
		{name: "prefix twice", scope: "errors", text: "errors: errors: fix nil context", want: "appear once"},
		{name: "missing prefix", scope: "errors", text: "fix nil context", want: "appear once"},
		{
			name:  "type prefix in the subject",
			scope: "router",
			text:  "router: fix: handle nil context",
			want:  "type or scope prefix",
		},
		{
			name:  "paragraph body",
			scope: "contrib",
			text:  "contrib: remove the release script\n\nForge now prepares the release.",
			want:  "body must be",
		},
		{
			name:  "many files without a body",
			scope: "contrib",
			text:  "contrib: add forge release",
			want:  "more than 5 files",
			files: 6,
		},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := tt.files
			if files == 0 {
				files = 1
			}
			assert.ErrorContains(t, commit.ValidateEdited(tt.scope, tt.text, files), tt.want)
		})
	}
}

func TestRender(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		scope string
		msg   commit.Message
		want  string
	}{
		{
			name:  "subject",
			scope: "errors",
			msg:   commit.Message{Subject: "fix nil context"},
			want:  "errors: fix nil context",
		},
		{
			name:  "subject and body",
			scope: "errors",
			msg:   commit.Message{Subject: "fix nil context", Body: "- check the argument"},
			want:  "errors: fix nil context\n\n- check the argument",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, commit.Render(tt.scope, tt.msg))
		})
	}
}
