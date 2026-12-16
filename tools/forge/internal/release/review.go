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
	"io"
	"sort"
	"strings"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/releasenotes"
)

type menuChoose func(c *nabat.Context, title string, items []string, current string) (string, error)

func formChoose(c *nabat.Context, title string, items []string, current string) (string, error) {
	choice := current
	if err := c.Form(nabat.WithSelectField(&choice, title, "", items, current)); err != nil {
		return "", err
	}
	return choice, nil
}

func typedConfirm(c *nabat.Context) (bool, error) {
	return c.Confirm("Type release to publish.", nabat.WithConfirmValue("release"))
}

func review(c *nabat.Context, v *reviewData, choose menuChoose, confirm func(c *nabat.Context) (bool, error)) (bool, error) {
	labels := []string{
		"Review release notes",
		"Review tag messages",
		"Review dependency updates",
		"Continue to confirmation",
		"Cancel release",
	}
	current := labels[0]
	for {
		choice, err := choose(c, "Release review", labels, current)
		if err != nil {
			return false, err
		}
		switch choice {
		case labels[0]:
			if err = showNotes(c, v, choose); err != nil {
				return false, err
			}
			current = labels[1]
		case labels[1]:
			if err = showTags(c, *v); err != nil {
				return false, err
			}
			current = labels[2]
		case labels[2]:
			if err = showDependencies(c, *v); err != nil {
				return false, err
			}
			current = labels[3]
		case labels[3]:
			if err = showConfirmation(c, *v); err != nil {
				return false, err
			}
			var ok bool
			ok, err = confirm(c)
			if err != nil {
				return false, err
			}
			if err = c.Context().Err(); err != nil {
				return false, err
			}
			return ok, nil
		case labels[4]:
			if err = c.Context().Err(); err != nil {
				return false, err
			}
			return false, nil
		default:
			return false, stop("unknown review choice %s", choice)
		}
	}
}

func showSummary(c *nabat.Context, v reviewData) {
	c.Println("Release Summary · " + v.Plan.ProjectName)
	c.Println("Planned release. Nothing is tagged yet.")
	fields := []nabat.Field{
		{Key: "Project", Value: v.Plan.ProjectName},
		{Key: "Modules", Value: countNoun(len(v.Plan.Modules), "module", "modules")},
		{Key: "Bumps", Value: bumpPhrase(v.Bump)},
		{Key: "Module tags", Value: countNoun(len(v.Plan.Modules), "planned", "planned")},
		{Key: "Project tag", Value: "1 planned (" + v.Plan.ProjectTag + ")"},
		{Key: "Dependency updates", Value: countNoun(dependencyModules(v), "module", "modules")},
		{Key: "Dependency commits", Value: countNoun(dependencyCommits(v), "planned", "planned")},
	}
	for i, line := range v.Go {
		key := ""
		if i == 0 {
			key = "Go"
		}
		fields = append(fields, nabat.Field{Key: key, Value: line})
	}
	c.Fields(fields).Print()
	showWarnings(c, v.Warnings)
	releaseTable(c, []string{"Module", "Current", "Next", "Bump", "Action"}, moduleRows(v))
}

func showWarnings(c *nabat.Context, lines []string) {
	for _, line := range lines {
		if line == "" || strings.HasPrefix(line, "  ") {
			c.Println(line)
			continue
		}
		c.Warn(line)
	}
}

func bumpPhrase(bump map[string]string) string {
	var major, minor, patch, custom int
	for _, kind := range bump {
		switch kind {
		case "major":
			major++
		case "minor":
			minor++
		case "patch":
			patch++
		default:
			custom++
		}
	}
	parts := []string{
		countNoun(major, "major", "major"),
		countNoun(minor, "minor", "minor"),
		countNoun(patch, "patch", "patch"),
	}
	if custom > 0 {
		parts = append(parts, countNoun(custom, "custom", "custom"))
	}
	return strings.Join(parts, ", ")
}

func dependencyModules(v reviewData) int {
	n := 0
	for _, m := range v.Plan.Modules {
		if len(m.Requires) > 0 {
			n++
		}
	}
	return n
}

func dependencyCommits(v reviewData) int {
	n := 0
	for _, m := range v.Plan.Modules {
		if m.NeedsCommit {
			n++
		}
	}
	return n
}

func moduleRows(v reviewData) [][]string {
	rows := make([][]string, 0, len(v.Plan.Modules))
	for _, m := range v.Plan.Modules {
		current := v.Previous[m.Path]
		if current == "" {
			current = "initial"
		}
		action := "Tag"
		if m.NeedsCommit {
			action = "Commit + tag"
		}
		rows = append(rows, []string{m.Dir, current, m.Version, v.Bump[m.Path], action})
	}
	return rows
}

// releaseTable uses Nabat's table. A narrow terminal uses fields so a long
// module name stays readable instead of being cut to an ellipsis.
func releaseTable(c *nabat.Context, headers []string, rows [][]string) {
	width := c.IO().TerminalWidth()
	if width > 0 && width < 64 {
		for _, row := range rows {
			fields := make([]nabat.Field, 0, len(headers))
			for i, header := range headers {
				value := ""
				if i < len(row) {
					value = row[i]
				}
				fields = append(fields, nabat.Field{Key: header, Value: value})
			}
			c.Fields(fields).Print()
		}
		return
	}
	opts := []nabat.TableOption{nabat.WithTableWrap(true)}
	if width > 0 {
		opts = append(opts, nabat.WithTableWidth(width))
	}
	c.Table(headers, rows, opts...)
}

func showNotes(c *nabat.Context, v *reviewData, choose menuChoose) error {
	labels := make([]string, 0, len(v.Sections)+2)
	for _, section := range v.Sections {
		labels = append(labels, section.Title)
	}
	labels = append(labels, "Full draft", "Back")
	current := "Full draft"
	if len(v.Sections) > 0 {
		current = v.Sections[0].Title
	}
	for {
		choice, err := choose(c, "Release notes", labels, current)
		if err != nil {
			return err
		}
		switch choice {
		case "Back":
			return nil
		case "Full draft":
			if err = c.Markdown(v.Plan.Notes); err != nil {
				return err
			}
		case "Module Versions":
			if len(v.Inventory) > 0 {
				showInventory(c, v.Inventory)
				break
			}
			if err = showSection(c, v.Sections, choice); err != nil {
				return err
			}
		default:
			if err = showSection(c, v.Sections, choice); err != nil {
				return err
			}
		}
		current = nextLabel(labels, choice)
	}
}

func showSection(c *nabat.Context, sections []releasenotes.Section, choice string) error {
	for _, section := range sections {
		if section.Title != choice {
			continue
		}
		return c.Markdown(section.Markdown)
	}
	return stop("unknown notes section %s", choice)
}

func nextLabel(labels []string, choice string) string {
	for i, label := range labels {
		if label == choice && i+1 < len(labels) {
			return labels[i+1]
		}
	}
	return choice
}

func showInventory(c *nabat.Context, rows []releasenotes.InventoryRow) {
	sorted := releasenotes.SortedInventory(rows)
	table := make([][]string, 0, len(sorted))
	for _, row := range sorted {
		prev, cur := row.Previous, row.Current
		if prev == "" {
			prev = "N/A"
		}
		if cur == "" {
			cur = "N/A"
		}
		table = append(table, []string{row.Dir, prev, cur, row.Status})
	}
	c.Println("Module Versions")
	releaseTable(c, []string{"Module", "Previous", "Current", "Status"}, table)
}

func showTags(c *nabat.Context, v reviewData) error {
	c.Println("Tag messages · " + v.Plan.ProjectTag)
	for _, m := range v.Plan.Modules {
		if m.NeedsCommit {
			c.Println(m.Dir + " " + m.Version)
			c.Println("Tag message available after the dependency commit.")
			continue
		}
		c.Println(v.Messages[m.Dir])
	}
	c.Println(v.ProjectMessage)
	return nil
}

func showDependencies(c *nabat.Context, v reviewData) error {
	var named string
	n := 0
	for _, m := range v.Plan.Modules {
		if len(m.Requires) == 0 {
			continue
		}
		n++
		named = m.Dir
		file := v.Files[m.Path]
		paths := make([]string, 0, len(m.Requires))
		for path := range m.Requires {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		rows := make([][]string, 0, len(paths))
		for _, path := range paths {
			rows = append(rows, []string{path, file.Requires[path], m.Requires[path]})
		}
		c.Println("Dependency updates · " + m.Dir + "/go.mod")
		releaseTable(c, []string{"Requirement", "Current", "Next"}, rows)
	}
	switch n {
	case 0:
		c.Println("No dependency updates.")
	case 1:
		c.Println("1 dependency commit required")
		c.Println("You will review the commit message before " + named + " is tagged.")
	default:
		c.Println(fmt.Sprintf("%d dependency commits required", n))
	}
	return nil
}

func showConfirmation(c *nabat.Context, v reviewData) error {
	tags := len(v.Plan.Modules) + 1
	var b strings.Builder
	fmt.Fprintf(&b, "Confirm release · %s\n", v.Plan.ProjectName)
	b.WriteString(c.Badge(nabat.IconWarning, fmt.Sprintf("Forge will push %s and %d tags to %s.", v.Plan.Branch, tags, v.Plan.Remote)))
	b.WriteByte('\n')
	b.WriteString("Pushed tags are public even if the draft stays private.\n")
	b.WriteString("Forge pushes in stages. Tags already pushed remain public if a later step fails.\n")
	var fields []nabat.Field
	for i, m := range v.Plan.Modules {
		key := ""
		if i == 0 {
			key = "Module tags"
		}
		fields = append(fields, nabat.Field{Key: key, Value: m.Tag})
	}
	fields = append(fields,
		nabat.Field{Key: "Project tag", Value: v.Plan.ProjectTag},
		nabat.Field{Key: "Dependency", Value: dependencyConfirm(v)},
		nabat.Field{Key: "GitHub", Value: "Create one unpublished draft"},
	)
	b.WriteString(c.Fields(fields).String())
	if _, err := io.WriteString(c.IO().Out, b.String()); err != nil {
		return err
	}
	return nil
}

func dependencyConfirm(v reviewData) string {
	var dirs []string
	for _, m := range v.Plan.Modules {
		if m.NeedsCommit {
			dirs = append(dirs, m.Dir)
		}
	}
	switch len(dirs) {
	case 0:
		return "No dependency commit"
	case 1:
		return "1 commit for " + dirs[0] + ", reviewed separately"
	case 2:
		return "2 commits for " + dirs[0] + " and " + dirs[1] + ", reviewed separately"
	default:
		return fmt.Sprintf("%d commits, reviewed separately", len(dirs))
	}
}
