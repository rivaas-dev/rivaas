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

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const subjectLimit = 50

var subjectVerbs = map[string]struct{}{
	"add": {}, "fix": {}, "update": {}, "remove": {}, "simplify": {},
	"extract": {}, "refactor": {}, "rename": {}, "move": {}, "clean": {}, "improve": {},
}

var conventionalPrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(\([^)]+\))?:`)

// ValidateSubject checks a model subject before the module prefix is added.
func ValidateSubject(subject string) error {
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return errSubjectEmpty
	}
	if strings.Contains(subject, "\n") {
		return errSubjectOneLine
	}
	if utf8.RuneCountInString(subject) > subjectLimit {
		return errSubjectTooLong
	}
	first, _ := utf8.DecodeRuneInString(subject)
	if !unicode.IsLower(first) || !unicode.IsLetter(first) {
		return errSubjectLowerLetter
	}
	if strings.HasSuffix(subject, ".") {
		return errSubjectPeriod
	}
	if strings.Contains(subject, "\u2014") || strings.Contains(subject, "\u2013") {
		return errSubjectDash
	}
	if strings.Contains(subject, "```") {
		return errSubjectMarkdown
	}
	if wrapped(subject) {
		return errSubjectQuotes
	}
	if conventionalPrefix.MatchString(subject) {
		return errSubjectPrefix
	}
	word, _, _ := strings.Cut(subject, " ")
	if _, ok := subjectVerbs[word]; !ok {
		return errSubjectVerb
	}
	for _, r := range subject {
		if unicode.Is(unicode.So, r) {
			return errSubjectEmoji
		}
	}

	return nil
}

func wrapped(subject string) bool {
	if len(subject) < 2 {
		return false
	}

	return (subject[0] == '"' && subject[len(subject)-1] == '"') ||
		(subject[0] == '\'' && subject[len(subject)-1] == '\'')
}

// Render builds the commit message. The scope is added once.
func Render(scope string, msg Message) string {
	line := scope + ": " + strings.TrimSpace(msg.Subject)
	body := strings.TrimSpace(msg.Body)
	if body == "" {
		return line
	}

	return line + "\n\n" + body
}

// ValidateDraft checks a model message before the module prefix is added.
func ValidateDraft(msg Message, files int) error {
	if err := ValidateSubject(strings.TrimSpace(msg.Subject)); err != nil {
		return err
	}

	return validateBody(strings.TrimSpace(msg.Body), files)
}

// ValidateEdited checks a message after the editor. The first line must start
// with "<scope>: " once, and the text after that prefix must pass [ValidateSubject].
// files is the number of paths in the commit. More than 5 requires a body.
func ValidateEdited(scope, text string, files int) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errMessageEmpty
	}
	prefix := scope + ": "
	if strings.Count(text, prefix) != 1 {
		return errPrefixOnce
	}
	line, rest, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(line, prefix) {
		return errPrefixFirstLine
	}
	if err := ValidateSubject(strings.TrimPrefix(line, prefix)); err != nil {
		return err
	}

	return validateBody(strings.TrimSpace(rest), files)
}

func validateBody(body string, files int) error {
	if body == "" {
		if files > 5 {
			return errBodyRequired
		}

		return nil
	}
	lines := strings.Split(body, "\n")
	if len(lines) > 3 {
		return errBodyShape
	}
	if files > 5 && len(lines) < 2 {
		return errBodyRequired
	}
	for _, line := range lines {
		rest, ok := strings.CutPrefix(line, "- ")
		if !ok || rest == "" {
			return errBodyShape
		}
		first, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsLower(first) || !unicode.IsLetter(first) {
			return errBodyShape
		}
	}

	return nil
}
