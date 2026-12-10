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

// Package releasenotes renders the release body from the model JSON and GitHub pulls.
package releasenotes

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/kaptinlin/jsonschema"

	_ "embed"
)

//go:embed schema.json
var schemaText string

//go:embed prompt.txt
var promptText string

//go:embed template.md
var templateText string

const diffLimit = 20000

var (
	loginAt = regexp.MustCompile(`@`)
	emDash  = regexp.MustCompile("\u2014|\u2013")
	prRef   = regexp.MustCompile(`#([0-9]+)`)
)

// ModelNotes is the JSON the model returns.
type ModelNotes struct {
	Highlights []string      `json:"highlights"`
	Modules    []ModelModule `json:"modules"`
}

// ModelModule is one module in the model JSON.
type ModelModule struct {
	Name      string              `json:"name"`
	Changes   map[string][]string `json:"changes"`
	Migration []string            `json:"migration"`
}

// PromptData is the untrusted text sent after the instruction.
type PromptData struct {
	Marker    string
	Modules   []PromptModule
	Inventory string
	Release   string
}

// PromptModule is one released module's input.
type PromptModule struct {
	Name     string
	Previous string
	Version  string
	Requires string
	Commits  string
	Diff     string
	Pulls    string
}

// Prompt builds the notes request.
func Prompt(data PromptData) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(promptText))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "schema %s\n%s\n", data.Marker, schemaText)
	fmt.Fprintf(&b, "modules %s\n", data.Marker)
	for _, mod := range data.Modules {
		fmt.Fprintf(&b, "module %s previous=%s version=%s\nrequires:\n%s\ncommits:\n%s\ndiff:\n%s\npulls:\n%s\n", mod.Name, mod.Previous, mod.Version, mod.Requires, cut(mod.Commits), cut(mod.Diff), mod.Pulls)
	}
	fmt.Fprintf(&b, "inventory %s\n%s\nrelease %s\n%s\n", data.Marker, data.Inventory, data.Marker, data.Release)

	return b.String()
}

func cut(text string) string {
	if len(text) <= diffLimit {
		return text
	}

	return text[:diffLimit] + "\n[diff truncated]\n"
}

// Validate checks model JSON against the schema and the release rules.
// allowed is the set of released directory names. pullNumbers maps a directory
// to the pull request numbers in that module's block.
func Validate(raw string, allowed []string, pullNumbers map[string]map[int]bool) (ModelNotes, error) {
	compiler := jsonschema.NewCompiler()
	schema, err := compiler.Compile([]byte(schemaText))
	if err != nil {
		return ModelNotes{}, err
	}
	var instance any
	if err = json.Unmarshal([]byte(raw), &instance); err != nil {
		return ModelNotes{}, fmt.Errorf("the model did not return JSON: %w", err)
	}
	result := schema.Validate(instance)
	if !result.IsValid() {
		return ModelNotes{}, fmt.Errorf("the release notes do not match the schema")
	}
	var notes ModelNotes
	if err = json.Unmarshal([]byte(raw), &notes); err != nil {
		return ModelNotes{}, err
	}
	if loginAt.MatchString(raw) {
		return ModelNotes{}, fmt.Errorf("the release notes name a contributor")
	}
	if emDash.MatchString(raw) {
		return ModelNotes{}, fmt.Errorf("the release notes contain an em dash or an en dash")
	}
	seen := map[string]bool{}
	for _, mod := range notes.Modules {
		if !slices.Contains(allowed, mod.Name) {
			return ModelNotes{}, fmt.Errorf("the release notes include %s, which is not in this release", mod.Name)
		}
		if seen[mod.Name] {
			return ModelNotes{}, fmt.Errorf("the release notes repeat %s", mod.Name)
		}
		seen[mod.Name] = true
		blob, marshalErr := json.Marshal(mod)
		if marshalErr != nil {
			return ModelNotes{}, marshalErr
		}
		for _, match := range prRef.FindAllStringSubmatch(string(blob), -1) {
			var n int
			if _, err = fmt.Sscanf(match[1], "%d", &n); err != nil {
				return ModelNotes{}, err
			}
			if !pullNumbers[mod.Name][n] {
				return ModelNotes{}, fmt.Errorf("the release notes mention #%d, which is not in the %s pull request block", n, mod.Name)
			}
		}
	}
	for _, name := range allowed {
		if !seen[name] {
			return ModelNotes{}, fmt.Errorf("the release notes omit %s", name)
		}
	}

	return notes, nil
}

// AssignCategory returns the first matching category title.
// ignore lists labels that drop the pull request.
func AssignCategory(labels []string, categories []Category, ignore []string) (string, bool) {
	for _, label := range labels {
		if slices.Contains(ignore, label) {
			return "", false
		}
	}
	for _, cat := range categories {
		for _, want := range cat.Labels {
			if want == "*" || slices.Contains(labels, want) {
				return cat.Title, true
			}
		}
	}

	return "", false
}

// Apply renders model JSON into the release body.
// versions maps a directory name to the selected version, including the leading v.
func Apply(notes ModelNotes, versions map[string]string, doc Document) (string, error) {
	doc.Highlights = notes.Highlights
	doc.Migrations = map[string][]string{}
	doc.Modules = nil
	for _, mod := range notes.Modules {
		doc.Modules = append(doc.Modules, ModuleChange{
			Dir:     mod.Name,
			Version: versions[mod.Name],
			Changes: mod.Changes,
		})
		doc.Migrations[mod.Name] = mod.Migration
	}

	return Render(doc)
}

// EmptyNotes builds notes when no module is released.
func EmptyNotes(inventory []InventoryRow, categories []Category, repoURL, previous, project string) (string, error) {
	return Render(Document{
		Inventory:       inventory,
		Categories:      categories,
		RepoURL:         repoURL,
		PreviousProject: previous,
		ProjectTag:      project,
		EmptyRelease:    true,
	})
}
