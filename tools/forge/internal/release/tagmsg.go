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
	"strings"
	"text/template"

	_ "embed"
)

//go:embed tag_module.tmpl
var moduleTagText string

//go:embed tag_project.tmpl
var projectTagText string

// TagModule is one line in a project tag message.
type TagModule struct {
	Name    string
	Version string
}

// CleanSubjects drops an exact "<dir>: " prefix and duplicate subjects.
func CleanSubjects(dir string, raw []string) []string {
	prefix := dir + ": "
	seen := map[string]struct{}{}
	var out []string
	for _, subject := range raw {
		subject = strings.TrimSpace(subject)
		subject = strings.TrimPrefix(subject, prefix)
		if subject == "" {
			continue
		}
		if _, ok := seen[subject]; ok {
			continue
		}
		seen[subject] = struct{}{}
		out = append(out, subject)
	}

	return out
}

// ModuleMessage renders an annotated module tag message.
func ModuleMessage(dir, version string, subjects []string) (string, error) {
	text, err := renderTag(moduleTagText, struct {
		Name     string
		Version  string
		Subjects []string
	}{Name: dir, Version: version, Subjects: CleanSubjects(dir, subjects)})
	if err != nil {
		return "", err
	}

	return text, rejectDash(text)
}

// ProjectMessage renders the aggregate tag message.
// calver is the date portion, such as 2026.12.10.
func ProjectMessage(calver string, modules []TagModule) (string, error) {
	text, err := renderTag(projectTagText, struct {
		Calver  string
		Modules []TagModule
	}{Calver: calver, Modules: modules})
	if err != nil {
		return "", err
	}

	return text, rejectDash(text)
}

func renderTag(src string, data any) (string, error) {
	tmpl, err := template.New("tag").Parse(src)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err = tmpl.Execute(&b, data); err != nil {
		return "", err
	}

	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

func rejectDash(text string) error {
	if strings.ContainsRune(text, '\u2014') || strings.ContainsRune(text, '\u2013') {
		return fmt.Errorf("tag message contains an em dash or an en dash")
	}

	return nil
}

// Preview is the text shown before the maintainer types release.
// A module that still needs a dependency commit does not include a tag message.
// The text does not predict go.sum bytes.
func Preview(plan Plan, messages map[string]string) string {
	var b strings.Builder
	for _, mod := range plan.Modules {
		fmt.Fprintf(&b, "%s\n", mod.Tag)
		for path, version := range mod.Requires {
			fmt.Fprintf(&b, "require %s %s\n", path, version)
		}
		if mod.NeedsCommit {
			b.WriteString("Tag message is shown after the dependency commit.\n")
		} else if msg := messages[mod.Dir]; msg != "" {
			b.WriteString(msg)
			if !strings.HasSuffix(msg, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	b.WriteString(plan.Notes)

	return b.String()
}
