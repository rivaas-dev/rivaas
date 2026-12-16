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
	"sort"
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

//go:embed template.md
var templateText string

const diffLimit = 20000

var (
	loginAt = regexp.MustCompile(`@`)
	emDash  = regexp.MustCompile("\u2014|\u2013")
	prRef   = regexp.MustCompile(`#([0-9]+)`)
)

// Highlight is one release-wide topic. Code is a Go usage example without a fence.
type Highlight struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Code  string `json:"code,omitempty"`
}

// ModelNotes is the JSON the model returns.
type ModelNotes struct {
	Highlights []Highlight   `json:"highlights"`
	Modules    []ModelModule `json:"modules"`
}

// Breaking is one breaking change. Code is the call a caller writes now, without a fence.
type Breaking struct {
	Body string `json:"body"`
	Code string `json:"code,omitempty"`
}

// ModelChanges is the category text for one module.
// A breaking item carries the caller edit. The other categories are sentences.
type ModelChanges struct {
	Breaking      []Breaking `json:"breaking"`
	Features      []string   `json:"features"`
	Enhancements  []string   `json:"enhancements"`
	Fixed         []string   `json:"fixed"`
	Documentation []string   `json:"documentation"`
	Dependencies  []string   `json:"dependencies"`
}

// ModelModule is one module in the model JSON.
type ModelModule struct {
	Name    string       `json:"name"`
	Changes ModelChanges `json:"changes"`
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
	// GoNote is the project Go and toolchain summary. It is not a dependency change.
	GoNote string
}

// ModulePrompt builds the request for one module.
// marker separates the instruction from the untrusted module text.
func ModulePrompt(marker string, mod PromptModule) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(modulePromptText))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "module %s\n%s previous=%s version=%s\nrequires:\n%s\ncommits:\n%s\ndiff:\n%s\npulls:\n%s\n",
		marker, mod.Name, mod.Previous, mod.Version, mod.Requires, cut(mod.Commits), packDiff(mod.Diff), mod.Pulls)
	if mod.GoNote != "" {
		fmt.Fprintf(&b, "go:\n%s\nThe project summary already reports these Go and toolchain changes. Do not repeat them as dependencies or as a separate entry for this module.\n", mod.GoNote)
	}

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
	for _, item := range mod.Changes.Breaking {
		fmt.Fprintf(&b, "breaking: %s\n", item.Body)
		if strings.TrimSpace(item.Code) != "" {
			fmt.Fprintf(&b, "breaking code:\n%s\n", item.Code)
		}
	}
	for _, line := range mod.Changes.Features {
		fmt.Fprintf(&b, "features: %s\n", line)
	}
	for _, line := range mod.Changes.Enhancements {
		fmt.Fprintf(&b, "enhancements: %s\n", line)
	}
	for _, line := range mod.Changes.Fixed {
		fmt.Fprintf(&b, "fixed: %s\n", line)
	}
	for _, line := range mod.Changes.Documentation {
		fmt.Fprintf(&b, "documentation: %s\n", line)
	}
	for _, line := range mod.Changes.Dependencies {
		fmt.Fprintf(&b, "dependencies: %s\n", line)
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
	var mod ModelModule
	if err := dec.Decode(&mod); err != nil {
		return ModelModule{}, fmt.Errorf("the model did not return JSON: %w", err)
	}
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
	if err = checkPullNumbers(mod, pullNumbers); err != nil {
		return ModelModule{}, err
	}

	return mod, nil
}

// ParseHighlights reads the highlights object.
// pullNumbers are the pull request numbers present in the module notes.
func ParseHighlights(raw string, pullNumbers map[int]bool) ([]Highlight, error) {
	raw = strings.TrimSpace(raw)
	if err := rejectProse(raw); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	var doc struct {
		Highlights []Highlight `json:"highlights"`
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
	for _, item := range doc.Highlights {
		if err := checkHighlight(item); err != nil {
			return nil, err
		}
	}
	if err := CheckHighlightNumbers(doc.Highlights, pullNumbers); err != nil {
		return nil, err
	}

	return doc.Highlights, nil
}

func checkHighlight(item Highlight) error {
	if strings.TrimSpace(item.Title) == "" || strings.Contains(item.Title, "\n") {
		return fmt.Errorf("the release notes contain an empty highlight title")
	}
	if strings.TrimSpace(item.Body) == "" || strings.Contains(item.Body, "\n") {
		return fmt.Errorf("the release notes contain an empty highlight")
	}
	return nil
}

// CheckHighlightNumbers rejects a pull request number that is not in the allowlist.
func CheckHighlightNumbers(highlights []Highlight, pullNumbers map[int]bool) error {
	var text strings.Builder
	for _, item := range highlights {
		fmt.Fprintf(&text, "%s\n%s\n%s\n", item.Title, item.Body, item.Code)
	}
	for _, match := range prRef.FindAllStringSubmatch(text.String(), -1) {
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
func fillChanges(changes ModelChanges) (ModelChanges, error) {
	var err error
	if changes.Breaking, err = fillBreaking(changes.Breaking); err != nil {
		return ModelChanges{}, err
	}
	if changes.Features, err = fillSentences(changes.Features); err != nil {
		return ModelChanges{}, err
	}
	if changes.Enhancements, err = fillSentences(changes.Enhancements); err != nil {
		return ModelChanges{}, err
	}
	if changes.Fixed, err = fillSentences(changes.Fixed); err != nil {
		return ModelChanges{}, err
	}
	if changes.Documentation, err = fillSentences(changes.Documentation); err != nil {
		return ModelChanges{}, err
	}
	if changes.Dependencies, err = fillSentences(changes.Dependencies); err != nil {
		return ModelChanges{}, err
	}

	return collapseChanges(changes), nil
}

func fillBreaking(items []Breaking) ([]Breaking, error) {
	if items == nil {
		return []Breaking{}, nil
	}
	for _, item := range items {
		if strings.TrimSpace(item.Body) == "" || strings.Contains(item.Body, "\n") {
			return nil, fmt.Errorf("the release notes contain an empty sentence")
		}
	}

	return items, nil
}

func fillSentences(items []string) ([]string, error) {
	if items == nil {
		return []string{}, nil
	}
	if err := checkSentences(items); err != nil {
		return nil, err
	}

	return items, nil
}

// collapseChanges keeps the first category for a repeated sentence.
// Breaking comes first, so it wins over a feature, enhancement, or fix.
// A go or toolchain directive note is not a dependency update.
func collapseChanges(changes ModelChanges) ModelChanges {
	seen := map[string]bool{}
	kept := make([]Breaking, 0, len(changes.Breaking))
	for _, item := range changes.Breaking {
		norm := sentenceKey(item.Body)
		if seen[norm] {
			continue
		}
		seen[norm] = true
		kept = append(kept, item)
	}
	changes.Breaking = kept
	changes.Features = collapseSentences("features", changes.Features, seen)
	changes.Enhancements = collapseSentences("enhancements", changes.Enhancements, seen)
	changes.Fixed = collapseSentences("fixed", changes.Fixed, seen)
	changes.Documentation = collapseSentences("documentation", changes.Documentation, seen)
	changes.Dependencies = collapseSentences("dependencies", changes.Dependencies, seen)

	return changes
}

func collapseSentences(key string, items []string, seen map[string]bool) []string {
	kept := make([]string, 0, len(items))
	for _, item := range items {
		if key == "dependencies" && directiveNote(item) {
			continue
		}
		norm := sentenceKey(item)
		if seen[norm] {
			continue
		}
		seen[norm] = true
		kept = append(kept, item)
	}

	return kept
}

func directiveNote(line string) bool {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "toolchain"):
		return true
	case strings.Contains(lower, "go directive"):
		return true
	case strings.Contains(lower, "minimum go"):
		return true
	case strings.Contains(lower, "requires go "):
		return true
	default:
		return false
	}
}

// DropCopiedHighlights removes a highlight that repeats a module sentence.
func DropCopiedHighlights(highlights []Highlight, modules []ModelModule) []Highlight {
	seen := map[string]bool{}
	for _, mod := range modules {
		for _, item := range mod.Changes.Breaking {
			seen[sentenceKey(item.Body)] = true
		}
		for _, item := range mod.Changes.Features {
			seen[sentenceKey(item)] = true
		}
		for _, item := range mod.Changes.Enhancements {
			seen[sentenceKey(item)] = true
		}
		for _, item := range mod.Changes.Fixed {
			seen[sentenceKey(item)] = true
		}
		for _, item := range mod.Changes.Documentation {
			seen[sentenceKey(item)] = true
		}
		for _, item := range mod.Changes.Dependencies {
			seen[sentenceKey(item)] = true
		}
	}
	kept := make([]Highlight, 0, len(highlights))
	for _, item := range highlights {
		if seen[sentenceKey(item.Body)] {
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func sentenceKey(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(text, "`", ""))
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

type diffPart struct {
	text string
	rank int
}

// packDiff keeps exported declaration changes from the unified diff when it
// is longer than diffLimit. Signatures are written before struct fields so
// one large file cannot push a later signature out of the budget. Tests,
// sums, and other files are omitted.
func packDiff(diff string) string {
	if len(diff) <= diffLimit {
		return diff
	}
	parts := splitDiffFiles(diff)
	if len(parts) <= 1 {
		return cut(diff)
	}
	sort.SliceStable(parts, func(i, j int) bool {
		return parts[i].rank > parts[j].rank
	})
	var signatures, fields []string
	omitted := 0
	for _, part := range parts {
		path := diffPath(part.text)
		switch {
		case part.rank == 0 || strings.HasSuffix(path, "_test.go"):
			omitted++
		case strings.HasSuffix(path, ".go"):
			sig, field := condenseGo(part.text)
			if sig == "" && field == "" {
				omitted++
				continue
			}
			if sig != "" {
				signatures = append(signatures, sig)
			}
			if field != "" {
				fields = append(fields, field)
			}
		case strings.HasSuffix(path, "go.mod"):
			if text := condenseMod(part.text); text != "" {
				signatures = append(signatures, text)
			} else {
				omitted++
			}
		default:
			omitted++
		}
	}
	var b strings.Builder
	writePieces(&b, signatures, &omitted)
	writePieces(&b, fields, &omitted)
	if omitted > 0 && !strings.Contains(b.String(), "[diff truncated]") {
		fmt.Fprintf(&b, "[%d files omitted]\n", omitted)
	}
	return b.String()
}

func writePieces(b *strings.Builder, pieces []string, omitted *int) {
	for _, text := range pieces {
		room := diffLimit - b.Len()
		if room < 80 {
			*omitted++
			continue
		}
		if len(text) > room {
			b.WriteString(text[:room])
			b.WriteString("\n[diff truncated]\n")
			*omitted++
			continue
		}
		b.WriteString(text)
		if !strings.HasSuffix(text, "\n") {
			b.WriteByte('\n')
		}
	}
}

func condenseGo(text string) (sigs, fields string) {
	header, _, _ := strings.Cut(text, "\n")
	var signatures, fieldLines strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		switch {
		case signatureLine(line):
			signatures.WriteString(line)
			signatures.WriteByte('\n')
		case fieldLine(line):
			fieldLines.WriteString(line)
			fieldLines.WriteByte('\n')
		}
	}
	if signatures.Len() > 0 {
		sigs = header + "\n" + signatures.String()
	}
	if fieldLines.Len() > 0 {
		fields = header + "\n" + fieldLines.String()
	}
	return sigs, fields
}

func condenseMod(text string) string {
	if len(text) <= 4000 && !strings.Contains(text, "// indirect") {
		return text
	}
	var b strings.Builder
	header, _, _ := strings.Cut(text, "\n")
	b.WriteString(header)
	b.WriteByte('\n')
	wrote := false
	for line := range strings.SplitSeq(text, "\n") {
		if len(line) == 0 || (line[0] != '+' && line[0] != '-') || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
			continue
		}
		if strings.Contains(line, "// indirect") {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
		wrote = true
	}
	if !wrote {
		return ""
	}
	return b.String()
}

func changedLine(line string) (string, []string, bool) {
	if line == "" || (line[0] != '+' && line[0] != '-') || strings.HasPrefix(line, "+++") || strings.HasPrefix(line, "---") {
		return "", nil, false
	}
	body := strings.TrimSpace(line[1:])
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return "", nil, false
	}
	return body, fields, true
}

func signatureLine(line string) bool {
	body, fields, ok := changedLine(line)
	if !ok {
		return false
	}
	switch fields[0] {
	case "func":
		if len(fields) >= 2 && !strings.HasPrefix(fields[1], "(") && exportedName(fields[1]) {
			return true
		}
		if _, after, found := strings.Cut(body, ")"); found {
			rest := strings.Fields(after)
			return len(rest) > 0 && exportedName(rest[0])
		}
		return false
	case "type", "var", "const":
		return len(fields) >= 2 && exportedName(fields[1])
	default:
		return false
	}
}

func fieldLine(line string) bool {
	_, fields, ok := changedLine(line)
	if !ok || len(fields) < 2 {
		return false
	}
	switch fields[0] {
	case "func", "type", "var", "const":
		return false
	default:
		return exportedName(fields[0])
	}
}

func exportedName(name string) bool {
	name = strings.TrimLeft(name, "*(")
	if i := strings.IndexAny(name, "(){;"); i >= 0 {
		name = name[:i]
	}
	if name == "" {
		return false
	}
	return name[0] >= 'A' && name[0] <= 'Z'
}

func splitDiffFiles(diff string) []diffPart {
	const marker = "diff --git "
	if !strings.Contains(diff, marker) {
		return []diffPart{{text: diff, rank: 1}}
	}
	rest := diff[strings.Index(diff, marker):]
	chunks := strings.Split(rest, "\n"+marker)
	parts := make([]diffPart, 0, len(chunks))
	for i, chunk := range chunks {
		text := chunk
		if i > 0 {
			text = marker + chunk
		}
		parts = append(parts, diffPart{text: text, rank: rankDiff(text)})
	}
	return parts
}

func rankDiff(text string) int {
	path := diffPath(text)
	switch {
	case strings.HasSuffix(path, ".sum"):
		return 0
	case strings.HasSuffix(path, "_test.go"):
		return 1
	case strings.HasSuffix(path, ".go") && exportedDiff(text):
		return 6
	case strings.HasSuffix(path, ".go"):
		return 4
	default:
		return 2
	}
}

func diffPath(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return ""
	}
	path := fields[3]
	path = strings.TrimPrefix(path, "b/")
	return path
}

func exportedDiff(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "-") {
			continue
		}
		body := strings.TrimSpace(line[1:])
		if strings.HasPrefix(body, "+++") || strings.HasPrefix(body, "---") {
			continue
		}
		fields := strings.Fields(body)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "func", "type", "var", "const":
			name := strings.TrimLeft(fields[1], "*(")
			if name != "" && name[0] >= 'A' && name[0] <= 'Z' {
				return true
			}
		}
	}
	return false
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

// ApplyDraft fills doc from the accepted notes and returns the draft.
// versions maps a directory name to the selected version, including the leading v.
func ApplyDraft(notes ModelNotes, versions map[string]string, doc Document) (DraftResult, error) {
	doc.Highlights = notes.Highlights
	doc.Modules = nil
	for _, mod := range notes.Modules {
		doc.Modules = append(doc.Modules, ModuleChange{
			Dir:     mod.Name,
			Version: versions[mod.Name],
			Changes: mod.Changes,
			Pulls:   doc.ModulePulls[mod.Name],
		})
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
