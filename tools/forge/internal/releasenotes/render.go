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

package releasenotes

import (
	"fmt"
	"sort"
	"strings"
)

// InventoryRow is one publishable module in the version table.
type InventoryRow struct {
	Dir      string
	Previous string
	Current  string
	PrevTag  string
	CurTag   string
	Status   string
	Group    int
}

// ModuleChange is the editorial text for one released module.
type ModuleChange struct {
	Dir     string
	Version string
	Changes ModelChanges
	Pulls   []Pull
}

// Pull is one pull request kept for the notes.
type Pull struct {
	Number      int
	Title       string
	Author      string
	URL         string
	Association string
}

// Category is one heading from .github/release.yml.
type Category struct {
	Title  string
	Labels []string
}

// Document is the rendered release body.
type Document struct {
	Highlights []Highlight
	Inventory  []InventoryRow
	Modules    []ModuleChange
	// ModulePulls maps a module directory to the pull requests whose commits touched it.
	ModulePulls     map[string][]Pull
	Categories      []Category
	NewContributors []string
	RepoURL         string
	PreviousProject string
	ProjectTag      string
	EmptyRelease    bool
}

// Render applies template.md to doc.
func Render(doc Document) (string, error) {
	values := map[string]string{
		"highlights":       renderHighlights(doc),
		"module_versions":  renderInventory(doc),
		"module_changes":   renderModules(doc),
		"new_contributors": strings.Join(doc.NewContributors, "\n"),
		"full_changelog":   renderChangelog(doc),
	}
	var b strings.Builder
	skipping := false
	for line := range strings.SplitSeq(templateText, "\n") {
		switch {
		case strings.HasPrefix(line, "{{#"):
			name := strings.TrimSuffix(strings.TrimPrefix(line, "{{#"), "}}")
			skipping = strings.TrimSpace(values[name]) == ""
		case strings.HasPrefix(line, "{{/"):
			skipping = false
		case strings.HasPrefix(line, "{{") && strings.HasSuffix(line, "}}"):
			if skipping {
				continue
			}
			name := strings.TrimSuffix(strings.TrimPrefix(line, "{{"), "}}")
			text, ok := values[name]
			if !ok {
				return "", fmt.Errorf("the release template has an unknown placeholder %s", name)
			}
			b.WriteString(text)
			if !strings.HasSuffix(text, "\n") {
				b.WriteByte('\n')
			}
		default:
			if skipping {
				continue
			}
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}

	return strings.TrimRight(b.String(), "\n") + "\n", nil
}

func renderHighlights(doc Document) string {
	if doc.EmptyRelease {
		return "No module changes in this release.\n"
	}
	if len(doc.Highlights) == 0 {
		return "No highlights.\n"
	}
	var b strings.Builder
	for i, item := range doc.Highlights {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "### %s\n\n%s\n", item.Title, item.Body)
		if code := strings.TrimSpace(item.Code); code != "" {
			b.WriteString("\n```go\n")
			b.WriteString(code)
			b.WriteString("\n```\n")
		}
	}

	return b.String()
}

// SortedInventory returns the inventory in the order used by the GitHub table.
func SortedInventory(rows []InventoryRow) []InventoryRow {
	sorted := append([]InventoryRow(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Group != sorted[j].Group {
			return sorted[i].Group < sorted[j].Group
		}
		return sorted[i].Dir < sorted[j].Dir
	})
	return sorted
}

func renderInventory(doc Document) string {
	rows := SortedInventory(doc.Inventory)
	var b strings.Builder
	b.WriteString("| Module | Previous | Current | Status | Changes |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, row := range rows {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
			row.Dir,
			versionCell(doc.RepoURL, row.Previous, row.PrevTag),
			versionCell(doc.RepoURL, row.Current, row.CurTag),
			row.Status,
			changesCell(doc.RepoURL, row),
		)
	}

	return b.String()
}

func versionCell(repo, version, tag string) string {
	if tag == "" || version == "" {
		return "N/A"
	}

	return fmt.Sprintf("[%s](%s/releases/tag/%s)", version, repo, tag)
}

func changesCell(repo string, row InventoryRow) string {
	switch row.Status {
	case "Updated":
		return fmt.Sprintf("[Compare](%s/compare/%s...%s)", repo, row.PrevTag, row.CurTag)
	case "New":
		return fmt.Sprintf("[View tag](%s/releases/tag/%s)", repo, row.CurTag)
	default:
		return "N/A"
	}
}

func renderModules(doc Document) string {
	if doc.EmptyRelease {
		return "No modules were released.\n"
	}
	var b strings.Builder
	for i, mod := range doc.Modules {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "### %s %s\n", mod.Dir, mod.Version)
		wrote := false
		for _, cat := range doc.Categories {
			if len(cat.Labels) == 1 && cat.Labels[0] == "*" {
				continue
			}
			if renderCategory(&b, cat.Title, mod.Changes) {
				wrote = true
			}
		}
		if !wrote {
			b.WriteString("\nNo notable changes.\n")
		}
		writeModulePulls(&b, mod.Dir, mod.Pulls)
	}

	return b.String()
}

func writeModulePulls(b *strings.Builder, dir string, pulls []Pull) {
	if len(pulls) == 0 {
		return
	}
	sorted := append([]Pull(nil), pulls...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Number < sorted[j].Number
	})
	b.WriteByte('\n')
	for _, pull := range sorted {
		title := pullTitle(dir, pull.Title)
		if title == "" {
			fmt.Fprintf(b, "[#%d](%s) by @%s\n", pull.Number, pull.URL, pull.Author)
			continue
		}
		fmt.Fprintf(b, "[#%d %s](%s) by @%s\n", pull.Number, title, pull.URL, pull.Author)
	}
}

// pullTitle is the pull request title shown under a module.
// A leading directory prefix and a trailing period repeat the heading or look like a second note.
func pullTitle(dir, title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if rest, ok := strings.CutPrefix(title, dir+":"); ok {
		title = strings.TrimSpace(rest)
	}
	title = strings.TrimRight(title, ".")
	return strings.NewReplacer("[", "(", "]", ")").Replace(title)
}

func renderCategory(b *strings.Builder, title string, changes ModelChanges) bool {
	if categoryKey(title) == "breaking" {
		if len(changes.Breaking) == 0 {
			return false
		}
		fmt.Fprintf(b, "\n#### %s\n\n", title)
		for i, item := range changes.Breaking {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(item.Body)
			b.WriteByte('\n')
			if code := strings.TrimSpace(item.Code); code != "" {
				b.WriteString("\n```go\n")
				b.WriteString(code)
				b.WriteString("\n```\n")
			}
		}
		return true
	}
	items := textItems(changes, categoryKey(title))
	if len(items) == 0 {
		return false
	}
	fmt.Fprintf(b, "\n#### %s\n\n", title)
	for _, item := range items {
		fmt.Fprintf(b, "- %s\n", item)
	}
	return true
}

func textItems(changes ModelChanges, key string) []string {
	switch key {
	case "features":
		return changes.Features
	case "enhancements":
		return changes.Enhancements
	case "fixed":
		return changes.Fixed
	case "documentation":
		return changes.Documentation
	case "dependencies":
		return changes.Dependencies
	default:
		return nil
	}
}

func categoryKey(title string) string {
	switch title {
	case "Breaking Changes":
		return "breaking"
	case "New Features":
		return "features"
	case "Enhancements":
		return "enhancements"
	case "Bug Fixes":
		return "fixed"
	case "Documentation":
		return "documentation"
	case "Dependencies":
		return "dependencies"
	default:
		return ""
	}
}

func renderChangelog(doc Document) string {
	if doc.PreviousProject != "" {
		return fmt.Sprintf("**Full Changelog**: %s/compare/%s...%s\n", doc.RepoURL, doc.PreviousProject, doc.ProjectTag)
	}

	return fmt.Sprintf("**Full Changelog**: %s/commits/%s\n", doc.RepoURL, doc.ProjectTag)
}

// Section is one reviewable piece of the release notes.
type Section struct {
	Title    string
	Markdown string
}

// DraftResult is the accepted release body and the review sections.
type DraftResult struct {
	Markdown string
	Sections []Section
	Breaking []string
}

// Draft renders doc and the review sections.
func Draft(doc Document) (DraftResult, error) {
	markdown, err := Render(doc)
	if err != nil {
		return DraftResult{}, err
	}
	sections := []Section{
		{Title: "Highlights", Markdown: "## Highlights\n\n" + renderHighlights(doc)},
		{Title: "Module Versions", Markdown: "## Module Versions\n\n" + renderInventory(doc)},
		{Title: "Module Changes", Markdown: "## Module Changes\n\n" + renderModules(doc)},
		{Title: "Full Changelog", Markdown: "## Full Changelog\n\n" + renderChangelog(doc)},
	}
	return DraftResult{Markdown: markdown, Sections: sections, Breaking: breakingLines(doc)}, nil
}

func breakingLines(doc Document) []string {
	var lines []string
	for _, mod := range doc.Modules {
		if len(mod.Changes.Breaking) == 0 {
			continue
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, mod.Dir)
		for _, item := range mod.Changes.Breaking {
			lines = append(lines, "  "+firstSentence(item.Body))
		}
	}
	return lines
}

// firstSentence is the summary form of a breaking item.
// The rest of the body stays in the release notes.
func firstSentence(body string) string {
	runes := []rune(body)
	tick := false
	for i, r := range runes {
		if r == '`' {
			tick = !tick
			continue
		}
		if tick || r != '.' {
			continue
		}
		if i+1 < len(runes) && runes[i+1] >= '0' && runes[i+1] <= '9' {
			continue
		}
		return string(runes[:i+1])
	}
	return strings.TrimSpace(body)
}
