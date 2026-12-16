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
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"
	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/discover"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/github"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

const repoURL = "https://github.com/rivaas-dev/rivaas"

type reviewData struct {
	Plan           Plan
	Files          map[string]ModuleFile
	Previous       map[string]string
	Messages       map[string]string
	ProjectMessage string
	Bump           map[string]string
	Sections       []releasenotes.Section
	Warnings       []string
	Info           []string
	Go             []string
	Inventory      []releasenotes.InventoryRow
}

// Run publishes one release. A checkpoint from an earlier run is reported and not resumed.
func Run(c *nabat.Context, cfg ai.Config, repo *git.Repository) error {
	ctx := c.Context()
	state, err := repo.ReleaseState(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if Exists(state) {
		cp, loadErr := Load(state)
		if loadErr != nil {
			return stop("%w", loadErr)
		}
		return Report(c, repo, cp)
	}
	if err = Preflight(ctx, repo); err != nil {
		return err
	}
	remote, err := PublishRemote(ctx, repo)
	if err != nil {
		return err
	}
	if err = Fetch(ctx, repo, remote); err != nil {
		return err
	}
	branch, err := repo.Branch(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if err = Synced(ctx, repo, remote, branch); err != nil {
		return err
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%w", err)
	}
	view, err := planRelease(c, cfg, repo, remote, branch, head)
	if err != nil {
		return err
	}
	gen := func(genCtx context.Context, prompt string) (commit.Message, error) {
		return commit.Generate(genCtx, cfg, prompt)
	}
	return reviewAndPublish(c, repo, state, view, formChoose, typedConfirm, gen, commit.UI{}, githubDraft, Remove)
}

// lookupToken is github.Token. Tests replace it to cancel at the token boundary.
var lookupToken = github.Token

func reviewAndPublish(c *nabat.Context, repo *git.Repository, state string, view reviewData, choose menuChoose, confirm func(*nabat.Context) (bool, error), gen commit.Generator, ui commit.UI, draft draftFn, remove func(string) error) error {
	ctx := c.Context()
	if err := ctx.Err(); err != nil {
		return err
	}
	showSummary(c, view)
	ok, err := review(c, &view, choose, confirm)
	if err != nil {
		return err
	}
	if err = c.Context().Err(); err != nil {
		return err
	}
	if !ok {
		return begin(false, state, view.Plan)
	}
	if err = recheck(ctx, repo, view.Plan); err != nil {
		return err
	}
	token, err := lookupToken()
	if err != nil {
		return stop("%w", err)
	}
	if err = c.Context().Err(); err != nil {
		return err
	}
	if err = ConfirmRemote(ctx, repo, view.Plan.Remote); err != nil {
		return err
	}
	if err = c.Context().Err(); err != nil {
		return err
	}
	if err = begin(true, state, view.Plan); err != nil {
		return err
	}
	cp, err := Load(state)
	if err != nil {
		return stop("load checkpoint: %w", err)
	}
	c.Println("Publication has started.")
	return publishLoaded(c, repo, state, token, &cp, view, gen, ui, draft, remove)
}

func recheck(ctx context.Context, repo *git.Repository, plan Plan) error {
	if err := repo.Preflight(ctx); err != nil {
		return stop("the work tree changed after approval. nothing was tagged: %w", err)
	}
	changes, err := repo.Status(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if len(changes) > 0 {
		return stop("%s", "the work tree has uncommitted changes. nothing was tagged.")
	}
	branch, err := repo.Branch(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if branch != plan.Branch {
		return stop("branch is %s, want %s. nothing was tagged.", branch, plan.Branch)
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if head != plan.Head {
		return stop("HEAD is %s, want %s. nothing was tagged.", head, plan.Head)
	}
	if err = Synced(ctx, repo, plan.Remote, plan.Branch); err != nil {
		return stop("%w", err)
	}
	return nil
}

func planRelease(c *nabat.Context, cfg ai.Config, repo *git.Repository, remote, branch, head string) (reviewData, error) {
	ctx := c.Context()
	mods, byPath, err := loadModules(ctx, repo)
	if err != nil {
		return reviewData{}, err
	}
	requires, edges := directEdges(mods, byPath)
	order, err := Build(mods, requires)
	if err != nil {
		return reviewData{}, err
	}
	tags, err := repo.Tags(ctx)
	if err != nil {
		return reviewData{}, err
	}
	changed, latest, subjects, shas, commits, err := changes(ctx, repo, mods, tags)
	if err != nil {
		return reviewData{}, err
	}
	set := ReleaseSet(order, changed, edges)
	selected := map[string]string{}
	bump := map[string]string{}
	for i, path := range set {
		mod := byPath[path]
		version, kind, chooseErr := chooseVersion(c, mod.Dir, mod.Path, latest[path], commits[path], releaseReasons(mod, selected, byPath, changed[path]), i+1, len(set))
		if chooseErr != nil {
			return reviewData{}, chooseErr
		}
		tag := mod.Dir + "/" + version
		exists, tagErr := repo.TagExists(ctx, tag)
		if tagErr != nil {
			return reviewData{}, stop("%w", tagErr)
		}
		if exists {
			return reviewData{}, stop("tag %s already exists. forge will not move it.", tag)
		}
		selected[path] = version
		bump[path] = kind
	}
	if len(set) > 0 {
		c.Success(countNoun(len(set), "module version selected", "module versions selected"))
	}
	modules, err := plannedModules(set, byPath, selected)
	if err != nil {
		return reviewData{}, err
	}
	now := time.Now().UTC()
	project, err := ProjectTag(now.Year(), int(now.Month()), now.Day(), func(name string) (bool, error) {
		return repo.TagExists(ctx, name)
	})
	if err != nil {
		return reviewData{}, err
	}
	calver := strings.TrimPrefix(project, "release-")
	cats, ignore, err := readCategories(repo.Root())
	if err != nil {
		return reviewData{}, err
	}
	rows := inventory(mods, selected, latest)
	info, goWarns, summary, goErr := goLines(ctx, repo, modules, byPath, latest)
	if goErr != nil {
		return reviewData{}, goErr
	}
	if err = ctx.Err(); err != nil {
		return reviewData{}, err
	}
	doc := releasenotes.Document{
		Inventory:       rows,
		Categories:      cats,
		RepoURL:         repoURL,
		PreviousProject: previousProject(tags, project),
		ProjectTag:      project,
	}
	goNote := strings.Join(append(append([]string{}, goWarns...), info...), "\n")
	drafted, _, err := releaseNotes(c, cfg, repo, modules, subjects, shas, latest, byPath, ignore, goNote, doc)
	if err != nil {
		return reviewData{}, err
	}
	messages := map[string]string{}
	for _, mod := range modules {
		if mod.NeedsCommit {
			continue
		}
		text, msgErr := ModuleMessage(mod.Dir, mod.Version, subjects[mod.Path])
		if msgErr != nil {
			return reviewData{}, msgErr
		}
		messages[mod.Dir] = text
	}
	tagModules := make([]TagModule, 0, len(modules))
	for _, mod := range modules {
		tagModules = append(tagModules, TagModule{Name: mod.Dir, Version: mod.Version})
	}
	projectMessage, msgErr := ProjectMessage(calver, tagModules)
	if msgErr != nil {
		return reviewData{}, msgErr
	}
	warnings := append([]string{}, drafted.Breaking...)
	plan := Plan{
		Remote:      remote,
		Branch:      branch,
		Head:        head,
		ProjectTag:  project,
		ProjectName: "Rivaas " + calver,
		Notes:       drafted.Markdown,
		Modules:     modules,
	}
	return reviewData{
		Plan:           plan,
		Files:          byPath,
		Previous:       latest,
		Messages:       messages,
		ProjectMessage: projectMessage,
		Bump:           bump,
		Sections:       drafted.Sections,
		Warnings:       warnings,
		Info:           info,
		Go:             summary,
		Inventory:      rows,
	}, nil
}

func begin(ok bool, path string, plan Plan) error {
	if !ok {
		return stop("%s", "release was not confirmed. nothing was tagged.")
	}

	return Create(path, plan)
}

func releaseNotes(c *nabat.Context, cfg ai.Config, repo *git.Repository, modules []PlanModule, subjects, shas map[string][]string, latest map[string]string, byPath map[string]ModuleFile, ignore []string, goNote string, doc releasenotes.Document) (releasenotes.DraftResult, map[string]map[int]bool, error) {
	if len(modules) == 0 {
		drafted, err := releasenotes.EmptyDraft(doc.Inventory, doc.Categories, repoURL, doc.PreviousProject, doc.ProjectTag)
		return drafted, nil, err
	}
	token, err := github.Token()
	if err != nil {
		return releasenotes.DraftResult{}, nil, stop("%w", err)
	}
	client, err := github.New(token)
	if err != nil {
		return releasenotes.DraftResult{}, nil, stop("%w", err)
	}
	return draftRelease(c, cfg, repo, modules, subjects, shas, latest, byPath, ignore, goNote, doc, client, ai.Generate)
}

func goLines(ctx context.Context, repo *git.Repository, modules []PlanModule, byPath map[string]ModuleFile, latest map[string]string) (info, warnings, summary []string, err error) {
	var facts []goFact
	for _, mod := range modules {
		if err = ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		file := byPath[mod.Path]
		currentTool := toolchainOf(filepath.Join(repo.Root(), mod.Dir, "go.mod"))
		prev := latest[mod.Path]
		if prev == "" {
			if file.Go != "" {
				facts = append(facts, goFact{Dir: mod.Dir, Kind: "initial", Next: file.Go})
			}
			continue
		}
		blob, blobErr := repo.Blob(ctx, mod.Dir+"/"+prev, filepath.Join(mod.Dir, "go.mod"))
		if err = ctx.Err(); err != nil {
			return nil, nil, nil, err
		}
		if blobErr != nil {
			continue
		}
		prevGo, prevTool := moduleDirectives(blob)
		if file.Go != "" && prevGo != "" {
			up, cmpErr := goIncreased(file.Go, prevGo)
			if cmpErr == nil && up {
				facts = append(facts, goFact{Dir: mod.Dir, Kind: "go", Next: file.Go})
			}
		}
		if currentTool != "" && prevTool != "" {
			up, cmpErr := goIncreased(currentTool, prevTool)
			if cmpErr == nil && up {
				facts = append(facts, goFact{Dir: mod.Dir, Kind: "toolchain", Next: currentTool})
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	info, warnings = formatGoFacts(facts)
	return info, warnings, goSummary(facts), nil
}

func toolchainOf(path string) string {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is a module go.mod inside the repository
	if err != nil {
		return ""
	}
	_, tool := moduleDirectives(data)
	return tool
}

func moduleDirectives(data []byte) (goVer, toolchain string) {
	file, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		return "", ""
	}
	if file.Go != nil {
		goVer = file.Go.Version
	}
	if file.Toolchain != nil {
		toolchain = file.Toolchain.Name
	}
	return goVer, toolchain
}

func loadModules(ctx context.Context, repo *git.Repository) ([]Module, map[string]ModuleFile, error) {
	deleted, err := repo.Deleted(ctx)
	if err != nil {
		return nil, nil, stop("%w", err)
	}
	dirs, err := discover.Publishable(repo.Root(), deleted)
	if err != nil {
		return nil, nil, stop("%w", err)
	}
	mods := make([]Module, 0, len(dirs))
	byPath := map[string]ModuleFile{}
	for _, dir := range dirs {
		file, parseErr := ParseModule(repo.Root(), dir)
		if parseErr != nil {
			return nil, nil, stop("%s", parseErr.Error())
		}
		mods = append(mods, Module{Path: file.Path, Dir: file.Dir})
		byPath[file.Path] = file
	}

	return mods, byPath, nil
}

func directEdges(mods []Module, byPath map[string]ModuleFile) (map[string][]string, map[string][]string) {
	known := map[string]bool{}
	for _, mod := range mods {
		known[mod.Path] = true
	}
	requires := map[string][]string{}
	edges := map[string][]string{}
	for _, mod := range mods {
		for _, dep := range byPath[mod.Path].Direct {
			if !known[dep] {
				continue
			}
			requires[mod.Path] = append(requires[mod.Path], dep)
			edges[dep] = append(edges[dep], mod.Path)
		}
	}

	return requires, edges
}

func changes(ctx context.Context, repo *git.Repository, mods []Module, tags []string) (map[string]bool, map[string]string, map[string][]string, map[string][]string, map[string][]string, error) {
	changed := map[string]bool{}
	latest := map[string]string{}
	subjects := map[string][]string{}
	shas := map[string][]string{}
	messages := map[string][]string{}
	for _, mod := range mods {
		ver, ok := LatestStable(tags, mod.Dir)
		if ok {
			latest[mod.Path] = ver
		}
		spec := moduleRange(mod.Dir, latest[mod.Path])
		lines, err := repo.Subjects(ctx, spec, mod.Dir, 0)
		if err != nil {
			return nil, nil, nil, nil, nil, stop("%w", err)
		}
		ids, err := repo.CommitIDs(ctx, spec, mod.Dir, 0)
		if err != nil {
			return nil, nil, nil, nil, nil, stop("%w", err)
		}
		full, err := repo.Messages(ctx, spec, mod.Dir, 0)
		if err != nil {
			return nil, nil, nil, nil, nil, stop("%w", err)
		}
		subjects[mod.Path] = lines
		shas[mod.Path] = ids
		messages[mod.Path] = full
		if !ok || len(lines) > 0 {
			changed[mod.Path] = true
		}
	}

	return changed, latest, subjects, shas, messages, nil
}

func plannedModules(set []string, byPath map[string]ModuleFile, selected map[string]string) ([]PlanModule, error) {
	out := make([]PlanModule, 0, len(set))
	for _, path := range set {
		file := byPath[path]
		requires := map[string]string{}
		for _, dep := range file.Direct {
			version, ok := selected[dep]
			if !ok || version == file.Requires[dep] {
				continue
			}
			if err := requireDirection(file.Requires[dep], version); err != nil {
				return nil, stop("%w", err)
			}
			requires[dep] = version
		}
		out = append(out, PlanModule{
			Path:        path,
			Dir:         file.Dir,
			Version:     selected[path],
			Tag:         file.Dir + "/" + selected[path],
			NeedsCommit: len(requires) > 0,
			Requires:    requires,
		})
	}
	return out, nil
}

func inventory(mods []Module, selected, latest map[string]string) []releasenotes.InventoryRow {
	rows := make([]releasenotes.InventoryRow, 0, len(mods))
	for _, mod := range mods {
		current, released := selected[mod.Path]
		prev := latest[mod.Path]
		if !released {
			tag := ""
			if prev != "" {
				tag = mod.Dir + "/" + prev
			}
			rows = append(rows, releasenotes.InventoryRow{
				Dir: mod.Dir, Previous: prev, Current: prev, PrevTag: tag, CurTag: tag, Status: "Unchanged", Group: 1,
			})

			continue
		}
		row := releasenotes.InventoryRow{
			Dir: mod.Dir, Previous: prev, Current: current, CurTag: mod.Dir + "/" + current, Status: "Updated",
		}
		if prev == "" {
			row.Status = "New"
			row.Previous = ""
		} else {
			row.PrevTag = mod.Dir + "/" + prev
		}
		rows = append(rows, row)
	}

	return rows
}

func readCategories(root string) ([]releasenotes.Category, []string, error) {
	data, err := os.ReadFile(filepath.Join(root, ".github", "release.yml")) //nolint:gosec // G304: repository release config
	if err != nil {
		return nil, nil, stop("%w", err)
	}
	cats, ignore, err := releasenotes.Categories(data)
	if err != nil {
		return nil, nil, stop("%w", err)
	}

	return cats, ignore, nil
}

func keepPulls(pulls []github.Pull, ignore []string) []releasenotes.Pull {
	out := make([]releasenotes.Pull, 0, len(pulls))
	for _, pull := range pulls {
		if excludedLabel(pull.Labels, ignore) {
			continue
		}
		out = append(out, releasenotes.Pull{
			Number:      pull.Number,
			Title:       pull.Title,
			Author:      pull.Author,
			URL:         pull.URL,
			Association: pull.Association,
		})
	}

	return out
}

func excludedLabel(labels, ignore []string) bool {
	for _, label := range labels {
		if slices.Contains(ignore, label) {
			return true
		}
	}
	return false
}

func newContributors(pulls []releasenotes.Pull) []string {
	var lines []string
	seen := map[string]bool{}
	for _, pull := range pulls {
		if pull.Association != "FIRST_TIME_CONTRIBUTOR" && pull.Association != "FIRST_TIMER" {
			continue
		}
		if seen[pull.Author] {
			continue
		}
		seen[pull.Author] = true
		lines = append(lines, fmt.Sprintf("* @%s made their first contribution in %s", pull.Author, pull.URL))
	}

	return lines
}

func uniquePulls(dst []releasenotes.Pull, seen map[int]bool, pull releasenotes.Pull) []releasenotes.Pull {
	if seen[pull.Number] {
		return dst
	}
	seen[pull.Number] = true

	return append(dst, pull)
}

type projectStamp struct {
	name  string
	year  int
	month int
	day   int
	index int
}

func parseProjectTag(tag string) (projectStamp, bool) {
	rest, ok := strings.CutPrefix(tag, "release-")
	if !ok {
		return projectStamp{}, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 && len(parts) != 4 {
		return projectStamp{}, false
	}
	var year, month, day, index int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return projectStamp{}, false
		}
		switch i {
		case 0:
			year = n
		case 1:
			month = n
		case 2:
			day = n
		default:
			index = n
		}
	}
	stamp := projectStamp{name: tag, year: year, month: month, day: day, index: index}

	return stamp, true
}

func (s projectStamp) before(other projectStamp) bool {
	if s.year != other.year {
		return s.year < other.year
	}
	if s.month != other.month {
		return s.month < other.month
	}
	if s.day != other.day {
		return s.day < other.day
	}

	return s.index < other.index
}

func previousProject(tags []string, current string) string {
	cur, curOK := parseProjectTag(current)
	var best projectStamp
	found := false
	for _, tag := range tags {
		if tag == current {
			continue
		}
		stamp, ok := parseProjectTag(tag)
		if !ok {
			continue
		}
		if curOK && !stamp.before(cur) {
			continue
		}
		if !found || best.before(stamp) {
			best = stamp
			found = true
		}
	}
	if !found {
		return ""
	}

	return best.name
}
