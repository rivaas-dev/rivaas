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

package commit

import "errors"

var (
	errNeedsTerminal = errors.New("forge commit needs a terminal")
	//nolint:staticcheck // ST1005: user-facing plan text
	errRepoNotReady = errors.New(
		"The repository is not ready for a normal commit.\nComplete the current Git operation and try again.",
	)

	errCursorFailed     = errors.New("cursor-agent failed")
	errCursorInvalidMsg = errors.New("cursor-agent returned an invalid commit message")
	// ErrCursorNotLoggedIn matches scripts/contrib/ai.sh.
	//
	//nolint:staticcheck // ST1005: user-facing shell parity
	ErrCursorNotLoggedIn = errors.New("Cursor Agent is not logged in. Run: cursor-agent login")
	//nolint:staticcheck // ST1005: user-facing shell parity with scripts/contrib/ai.sh
	errCursorUnavailable = errors.New("Cursor Agent is not available.")

	errSubjectEmpty       = errors.New("subject is empty")
	errSubjectOneLine     = errors.New("subject must be one line")
	errSubjectTooLong     = errors.New("subject is longer than 50 characters")
	errSubjectLowerLetter = errors.New("subject must start with a lowercase letter")
	errSubjectPeriod      = errors.New("subject must not end with a period")
	errSubjectDash        = errors.New("subject must not contain a dash")
	errSubjectMarkdown    = errors.New("subject must not contain Markdown")
	errSubjectQuotes      = errors.New("subject must not be wrapped in quotes")
	errSubjectPrefix      = errors.New("subject must not start with a type or scope prefix")
	errSubjectEmoji       = errors.New("subject must not contain an emoji")
	errMessageEmpty       = errors.New("commit message is empty")
	errPrefixOnce         = errors.New("module prefix must appear once")
	errPrefixFirstLine    = errors.New("first line must start with the module prefix")
)
