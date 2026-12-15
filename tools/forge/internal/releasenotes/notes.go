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
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/kaptinlin/jsonschema"

	_ "embed"
)

//go:embed schema.json
var schemaText string

//go:embed prompt.txt
var modulePromptText string

//go:embed highlights_prompt.txt
var highlightsPromptText string

var noteCategories = []string{
	"breaking",
	"features",
	"enhancements",
	"fixed",
	"documentation",
	"dependencies",
}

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

// ModulePrompt builds the request for one module.
// marker separates the instruction from the untrusted module text.
func ModulePrompt(marker string, mod PromptModule) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(modulePromptText))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "module %s\n%s previous=%s version=%s\nrequires:\n%s\ncommits:\n%s\ndiff:\n%s\npulls:\n%s\n",
		marker, mod.Name, mod.Previous, mod.Version, mod.Requires, cut(mod.Commits), cut(mod.Diff), mod.Pulls)

	return b.String()
}

// HighlightsPrompt builds the request for the release highlights.
// The module notes are the parsed module objects, not the diffs.
func HighlightsPrompt(marker string, modules []ModelModule) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(highlightsPromptText))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "modules %s\n", marker)
	for _, mod := range modules {
		b.WriteString(moduleBrief(mod))
	}

	return b.String()
}

func moduleBrief(mod ModelModule) string {
	var b strings.Builder
	fmt.Fprintf(&b, "module %s\n", mod.Name)
	for _, key := range noteCategories {
		for _, line := range mod.Changes[key] {
			fmt.Fprintf(&b, "%s: %s\n", key, line)
		}
	}
	for _, line := range mod.Migration {
		fmt.Fprintf(&b, "migration: %s\n", line)
	}

	return b.String()
}

// ParseModule reads one module object.
// name is the module this request was for. pullNumbers are the pull request
// numbers included in that module's block. A nil map allows no numbers.
func ParseModule(raw, name string, pullNumbers map[int]bool) (ModelModule, error) {
	raw = strings.TrimSpace(raw)
	if err := rejectProse(raw); err != nil {
		return ModelModule{}, err
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	// The model often copies version and previous from the prompt. The release
	// already chose those values, so they are accepted and dropped.
	var wire struct {
		ModelModule
		Version  string `json:"version"`
		Previous string `json:"previous"`
	}
	if err := dec.Decode(&wire); err != nil {
		return ModelModule{}, fmt.Errorf("the model did not return JSON: %w", err)
	}
	mod := wire.ModelModule
	if err := oneJSONValue(dec); err != nil {
		return ModelModule{}, err
	}
	if mod.Name != name {
		return ModelModule{}, fmt.Errorf("the release notes for %s used the name %s", name, mod.Name)
	}
	changes, err := fillChanges(mod.Changes)
	if err != nil {
		return ModelModule{}, err
	}
	mod.Changes = changes
	if mod.Migration == nil {
		mod.Migration = []string{}
	}
	if err = checkSentences(mod.Migration); err != nil {
		return ModelModule{}, err
	}
	if err = checkPullNumbers(mod, pullNumbers); err != nil {
		return ModelModule{}, err
	}

	return mod, nil
}

// ParseHighlights reads the highlights object.
// pullNumbers are the pull request numbers present in the module notes.
func ParseHighlights(raw string, pullNumbers map[int]bool) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if err := rejectProse(raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var doc struct {
		Highlights []string `json:"highlights"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("the model did not return JSON: %w", err)
	}
	if err := oneJSONValue(dec); err != nil {
		return nil, err
	}
	if doc.Highlights == nil {
		return nil, fmt.Errorf("the release notes are missing highlights")
	}
	if err := checkSentences(doc.Highlights); err != nil {
		return nil, err
	}
	if err := CheckHighlightNumbers(doc.Highlights, pullNumbers); err != nil {
		return nil, err
	}

	return doc.Highlights, nil
}

// CheckHighlightNumbers rejects a pull request number that is not in the allowlist.
func CheckHighlightNumbers(highlights []string, pullNumbers map[int]bool) error {
	for _, match := range prRef.FindAllStringSubmatch(strings.Join(highlights, "\n"), -1) {
		var n int
		if _, err := fmt.Sscanf(match[1], "%d", &n); err != nil {
			return err
		}
		if !pullNumbers[n] {
			return fmt.Errorf("the release notes mention #%d, which is not in the module notes", n)
		}
	}
	return nil
}

func oneJSONValue(dec *json.Decoder) error {
	var extra struct{}
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("the model returned extra JSON")
	}

	return nil
}

func rejectProse(raw string) error {
	if loginAt.MatchString(raw) {
		return fmt.Errorf("the release notes name a contributor")
	}
	if emDash.MatchString(raw) {
		return fmt.Errorf("the release notes contain an em dash or an en dash")
	}

	return nil
}

// fillChanges supplies an empty list for a category the model left out.
// An omitted category means that category does not apply.
func fillChanges(changes map[string][]string) (map[string][]string, error) {
	if changes == nil {
		changes = map[string][]string{}
	}
	for _, key := range noteCategories {
		items, ok := changes[key]
		if !ok || items == nil {
			changes[key] = []string{}
			continue
		}
		if err := checkSentences(items); err != nil {
			return nil, err
		}
	}
	if len(changes) != len(noteCategories) {
		return nil, fmt.Errorf("the release notes include an unknown category")
	}

	return changes, nil
}

func checkSentences(items []string) error {
	for _, item := range items {
		if strings.TrimSpace(item) == "" {
			return fmt.Errorf("the release notes contain an empty sentence")
		}
	}

	return nil
}

func checkPullNumbers(mod ModelModule, pullNumbers map[int]bool) error {
	blob, err := json.Marshal(mod)
	if err != nil {
		return err
	}
	for _, match := range prRef.FindAllStringSubmatch(string(blob), -1) {
		var n int
		if _, err = fmt.Sscanf(match[1], "%d", &n); err != nil {
			return err
		}
		if !pullNumbers[n] {
			return fmt.Errorf("the release notes mention #%d, which is not in the %s pull request block", n, mod.Name)
		}
	}

	return nil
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

// ApplyDraft fills doc from the accepted notes and returns the draft.
// versions maps a directory name to the selected version, including the leading v.
func ApplyDraft(notes ModelNotes, versions map[string]string, doc Document) (DraftResult, error) {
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
	return Draft(doc)
}

// EmptyDraft builds the empty release draft.
func EmptyDraft(inventory []InventoryRow, categories []Category, repoURL, previous, project string) (DraftResult, error) {
	return Draft(Document{
		Inventory:       inventory,
		Categories:      categories,
		RepoURL:         repoURL,
		PreviousProject: previous,
		ProjectTag:      project,
		EmptyRelease:    true,
	})
}
