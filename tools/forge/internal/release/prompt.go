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
	"sort"
	"strings"

	"nabat.dev/nabat"
)

// versionChoice is one row in the version menu. Custom has an empty Version
// until the maintainer types one.
type versionChoice struct {
	Kind    string
	Version string
}

func (v versionChoice) String() string {
	switch v.Kind {
	case "patch":
		return fmt.Sprintf("%-7s %s", "Patch", v.Version)
	case "minor":
		return fmt.Sprintf("%-7s %s", "Minor", v.Version)
	case "major":
		return fmt.Sprintf("%-7s %s", "Major", v.Version)
	default:
		return "Custom"
	}
}

func chooseVersion(c *nabat.Context, dir, modulePath, latest string, messages, reasons []string, index, total int) (string, string, error) {
	offered, err := Offered(latest, modulePath)
	if err != nil {
		return "", "", stop("%s", err.Error())
	}
	choices := make([]versionChoice, 0, len(offered)+1)
	var fallback versionChoice
	for _, item := range offered {
		choice := item
		choices = append(choices, choice)
		if item.Kind == "minor" || fallback.Version == "" {
			fallback = choice
		}
	}
	choices = append(choices, versionChoice{Kind: "custom"})
	// The note is part of the form, so the module text leaves with the menu.
	// The leading newline is in that note too, so the gap above a later module
	// leaves with the menu and does not stay between confirmation lines.
	choice := fallback
	title, body := versionNote(dir, latest, messages, reasons, index, total)
	err = c.Form(
		nabat.WithFormNote("\n"+title, body),
		nabat.WithSelectField(&choice, "Select next version", "", choices, fallback),
	)
	if err != nil {
		return "", "", stop("%s", err.Error())
	}
	version := choice.Version
	kind := choice.Kind
	if choice.Kind == "custom" {
		raw, inputErr := c.TextInput("Version")
		if inputErr != nil {
			return "", "", stop("%s", inputErr.Error())
		}
		version, err = ValidateCustom(raw, latest, modulePath)
		if err != nil {
			return "", "", stop("%s", err.Error())
		}
		kind = "custom"
	} else if _, err = ValidateCustom(version, latest, modulePath); err != nil {
		return "", "", stop("%s", err.Error())
	}
	prev := latest
	if prev == "" {
		prev = "initial"
	}
	c.Success(fmt.Sprintf("%-8s %s → %s   %s", dir, prev, version, kind))

	return version, kind, nil
}

func versionNote(dir, latest string, messages, reasons []string, index, total int) (string, string) {
	label := "initial release"
	if latest != "" {
		label = latest
	}
	cleaned := CleanSubjects(dir, messages)
	var lines []string
	switch {
	case latest == "" && len(cleaned) == 0:
		lines = append(lines, "This is the initial release. This module has no commits yet.")
	case latest == "":
		lines = append(lines, fmt.Sprintf("This is the initial release. %d commits", len(cleaned)))
		lines = append(lines, noteItems(cleaned)...)
	case len(cleaned) == 0:
		lines = append(lines, "No unreleased commits.")
	default:
		lines = append(lines, fmt.Sprintf("%d unreleased commits", len(cleaned)))
		lines = append(lines, noteItems(cleaned)...)
	}
	if len(reasons) > 0 {
		lines = append(lines, "This module needs a release because these internal dependencies change:")
		lines = append(lines, noteItems(reasons)...)
	}

	return dir + " · " + label + "    " + fmt.Sprintf("%d / %d", index, total), escapeNote(strings.Join(lines, "\n"))
}

func noteItems(items []string) []string {
	var lines []string
	for _, item := range items {
		parts := strings.Split(item, "\n")
		// Git leaves a blank line between the subject and the body.
		if len(parts) > 1 && parts[1] == "" {
			parts = append(parts[:1], parts[2:]...)
		}
		for i, part := range parts {
			if i == 0 {
				lines = append(lines, "• "+part)
				continue
			}
			lines = append(lines, "  "+part)
		}
	}

	return lines
}

// escapeNote keeps commit text literal. A Huh note treats backslash, underscore,
// asterisk, and backtick as markup.
func escapeNote(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '_', '*', '`':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}

	return b.String()
}

func releaseReasons(file ModuleFile, selected map[string]string, byPath map[string]ModuleFile, ownChange bool) []string {
	var lines []string
	for _, dep := range file.Direct {
		version, ok := selected[dep]
		if !ok || version == file.Requires[dep] {
			continue
		}
		name := dep
		if depFile, known := byPath[dep]; known {
			name = depFile.Dir
		}
		lines = append(lines, name+" "+version)
	}
	if len(lines) == 0 && !ownChange {
		return []string{"a module it depends on is in this release"}
	}

	return lines
}

func moduleRange(dir, latest string) string {
	if latest == "" {
		return ""
	}

	return dir + "/" + latest + "..HEAD"
}

func requireLines(requires map[string]string, byPath map[string]ModuleFile) string {
	if len(requires) == 0 {
		return ""
	}
	lines := make([]string, 0, len(requires))
	for path, version := range requires {
		name := path
		if file, ok := byPath[path]; ok {
			name = file.Dir
		}
		lines = append(lines, name+" "+version)
	}
	sort.Strings(lines)

	return strings.Join(lines, "\n")
}
