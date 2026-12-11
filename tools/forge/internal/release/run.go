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
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/discover"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/github"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

const repoURL = "https://github.com/rivaas-dev/rivaas"

// Run publishes one release. A checkpoint from an earlier run is reported and not resumed.
func Run(c *nabat.Context, cfg ai.Config, repo *git.Repository) error {
	ctx := c.Context()
	state, err := repo.ReleaseState(ctx)
	if err != nil {
		return stop("%s", err.Error())
	}
	if Exists(state) {
		cp, loadErr := Load(state)
		if loadErr != nil {
			return stop("%s", loadErr.Error())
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
		return stop("%s", err.Error())
	}
	if err = Synced(ctx, repo, remote, branch); err != nil {
		return err
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%s", err.Error())
	}
	plan, messages, err := planRelease(c, cfg, repo, remote, branch, head)
	if err != nil {
		return err
	}
	c.Println(Preview(plan, messages))
	ok, err := c.Confirm("Type release to publish.", nabat.WithConfirmValue("release"))
	if err != nil {
		return err
	}
	if !ok {
		return begin(false, state, plan)
	}
	token, err := github.Token()
	if err != nil {
		return stop("%s", err.Error())
	}
	if err = begin(true, state, plan); err != nil {
		return err
	}
	c.Println("Publication has started.")
	cp, err := Load(state)
	if err != nil {
		return stop("%s", err.Error())
	}
	if err = publishModules(c, cfg, repo, state, &cp); err != nil {
		return err
	}
	if err = publishProject(ctx, repo, state, &cp); err != nil {
		return err
	}
	client, err := github.New(token)
	if err != nil {
		return stop("%s", err.Error())
	}
	url, draftErr := client.Draft(ctx, cp.Plan.ProjectTag, cp.Plan.Head, cp.Plan.ProjectName, cp.Plan.Notes)
	if draftErr != nil {
		return FinishDraft(state, &cp, "", draftErr)
	}
	c.Success("Draft", "url", url)

	return FinishDraft(state, &cp, url, nil)
}

func planRelease(c *nabat.Context, cfg ai.Config, repo *git.Repository, remote, branch, head string) (Plan, map[string]string, error) {
	ctx := c.Context()
	mods, byPath, err := loadModules(ctx, repo)
	if err != nil {
		return Plan{}, nil, err
	}
	requires, edges := directEdges(mods, byPath)
	order, err := Build(mods, requires)
	if err != nil {
		return Plan{}, nil, err
	}
	tags, err := repo.Tags(ctx)
	if err != nil {
		return Plan{}, nil, err
	}
	changed, latest, subjects, shas, commits, err := changes(ctx, repo, mods, tags)
	if err != nil {
		return Plan{}, nil, err
	}
	set := ReleaseSet(order, changed, edges)
	selected := map[string]string{}
	for _, path := range set {
		mod := byPath[path]
		version, chooseErr := chooseVersion(c, mod.Dir, mod.Path, latest[path], commits[path], releaseReasons(mod, selected, byPath, changed[path]))
		if chooseErr != nil {
			return Plan{}, nil, chooseErr
		}
		tag := mod.Dir + "/" + version
		exists, tagErr := repo.TagExists(ctx, tag)
		if tagErr != nil {
			return Plan{}, nil, stop("%s", tagErr.Error())
		}
		if exists {
			return Plan{}, nil, stop("tag %s already exists. forge will not move it.", tag)
		}
		selected[path] = version
	}
	modules := plannedModules(set, byPath, selected)
	now := time.Now().UTC()
	project, err := ProjectTag(now.Year(), int(now.Month()), now.Day(), func(name string) (bool, error) {
		return repo.TagExists(ctx, name)
	})
	if err != nil {
		return Plan{}, nil, err
	}
	calver := strings.TrimPrefix(project, "release-")
	cats, ignore, err := readCategories(repo.Root())
	if err != nil {
		return Plan{}, nil, err
	}
	rows := inventory(mods, selected, latest)
	doc := releasenotes.Document{
		Inventory:       rows,
		Categories:      cats,
		RepoURL:         repoURL,
		PreviousProject: previousProject(tags, project),
		ProjectTag:      project,
	}
	notes, err := releaseNotes(len(set) == 0, func() (string, error) {
		return modelNotes(c, cfg, repo, modules, subjects, shas, latest, byPath, cats, ignore, doc)
	}, rows, cats, doc.PreviousProject, project)
	if err != nil {
		return Plan{}, nil, err
	}
	messages := map[string]string{}
	for _, mod := range modules {
		if mod.NeedsCommit {
			continue
		}
		text, msgErr := ModuleMessage(mod.Dir, mod.Version, subjects[mod.Path])
		if msgErr != nil {
			return Plan{}, nil, msgErr
		}
		messages[mod.Dir] = text
	}
	tagModules := make([]TagModule, 0, len(modules))
	for _, mod := range modules {
		tagModules = append(tagModules, TagModule{Name: mod.Dir, Version: mod.Version})
	}
	if _, msgErr := ProjectMessage(calver, tagModules); msgErr != nil {
		return Plan{}, nil, msgErr
	}
	plan := Plan{
		Remote:      remote,
		Branch:      branch,
		Head:        head,
		ProjectTag:  project,
		ProjectName: "Rivaas " + calver,
		Notes:       notes,
		Modules:     modules,
	}

	return plan, messages, nil
}

func begin(ok bool, path string, plan Plan) error {
	if !ok {
		return stop("%s", "release was not confirmed. nothing was tagged.")
	}

	return Create(path, plan)
}

func releaseNotes(empty bool, gen func() (string, error), rows []releasenotes.InventoryRow, cats []releasenotes.Category, previous, project string) (string, error) {
	if empty {
		return releasenotes.EmptyNotes(rows, cats, repoURL, previous, project)
	}

	return gen()
}

func loadModules(ctx context.Context, repo *git.Repository) ([]Module, map[string]ModuleFile, error) {
	deleted, err := repo.Deleted(ctx)
	if err != nil {
		return nil, nil, stop("%s", err.Error())
	}
	dirs, err := discover.Publishable(repo.Root(), deleted)
	if err != nil {
		return nil, nil, stop("%s", err.Error())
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
			return nil, nil, nil, nil, nil, stop("%s", err.Error())
		}
		ids, err := repo.CommitIDs(ctx, spec, mod.Dir, 0)
		if err != nil {
			return nil, nil, nil, nil, nil, stop("%s", err.Error())
		}
		full, err := repo.Messages(ctx, spec, mod.Dir, 0)
		if err != nil {
			return nil, nil, nil, nil, nil, stop("%s", err.Error())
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

func plannedModules(set []string, byPath map[string]ModuleFile, selected map[string]string) []PlanModule {
	out := make([]PlanModule, 0, len(set))
	for _, path := range set {
		file := byPath[path]
		requires := map[string]string{}
		needs := false
		for _, dep := range file.Direct {
			version, ok := selected[dep]
			if !ok || version == file.Requires[dep] {
				continue
			}
			requires[dep] = version
			needs = true
		}
		out = append(out, PlanModule{
			Path:        path,
			Dir:         file.Dir,
			Version:     selected[path],
			Tag:         file.Dir + "/" + selected[path],
			NeedsCommit: needs,
			Requires:    requires,
		})
	}

	return out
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
		return nil, nil, stop("%s", err.Error())
	}
	cats, ignore, err := releasenotes.Categories(data)
	if err != nil {
		return nil, nil, stop("%s", err.Error())
	}

	return cats, ignore, nil
}

func modelNotes(c *nabat.Context, cfg ai.Config, repo *git.Repository, modules []PlanModule, subjects, shas map[string][]string, latest map[string]string, byPath map[string]ModuleFile, cats []releasenotes.Category, ignore []string, doc releasenotes.Document) (string, error) {
	ctx := c.Context()
	token, err := github.Token()
	if err != nil {
		return "", stop("%s", err.Error())
	}
	client, err := github.New(token)
	if err != nil {
		return "", stop("%s", err.Error())
	}
	var aggregate []releasenotes.Pull
	seenPull := map[int]bool{}
	var rawMarker [4]byte
	if _, err = rand.Read(rawMarker[:]); err != nil {
		return "", err
	}
	promptModules := make([]releasenotes.PromptModule, 0, len(modules))
	allowed := make([]string, 0, len(modules))
	numbers := map[string]map[int]bool{}
	versions := map[string]string{}
	// Pull requests and diffs run before drafting. Show them, or the
	// terminal stays blank until the first notes request.
	err = c.Spinner(func(sp *nabat.Spinner) error {
		for _, mod := range modules {
			sp.SetText("Gathering release data for " + mod.Dir)
			allowed = append(allowed, mod.Dir)
			versions[mod.Dir] = mod.Version
			numbers[mod.Dir] = map[int]bool{}
			modulePulls, pullErr := pullsForCommits(ctx, client, shas[mod.Path])
			if pullErr != nil {
				return stop("%s", pullErr.Error())
			}
			kept := keepPulls(modulePulls, cats, ignore)
			var block strings.Builder
			for _, pull := range kept {
				fmt.Fprintf(&block, "#%d %s\n", pull.Number, pull.Title)
				numbers[mod.Dir][pull.Number] = true
				aggregate = uniquePulls(aggregate, seenPull, pull)
			}
			spec := moduleRange(mod.Dir, latest[mod.Path])
			diff, diffErr := repo.DiffRange(ctx, spec, mod.Dir)
			if diffErr != nil {
				return stop("%s", diffErr.Error())
			}
			promptModules = append(promptModules, releasenotes.PromptModule{
				Name:     mod.Dir,
				Previous: latest[mod.Path],
				Version:  mod.Version,
				Requires: requireLines(mod.Requires, byPath),
				Commits:  strings.Join(subjects[mod.Path], "\n"),
				Diff:     diff,
				Pulls:    block.String(),
			})
		}
		sp.SetText("Gathered release data")

		return nil
	}, nabat.WithTitle("Gathering release data"))
	if err != nil {
		return "", err
	}
	doc.Pulls = aggregate
	doc.NewContributors = newContributors(aggregate)
	marker := fmt.Sprintf("RIVAAS_DATA_%x", rawMarker)
	parsed := make([]releasenotes.ModelModule, 0, len(promptModules))
	for _, mod := range promptModules {
		prompt := commit.Redact(releasenotes.ModulePrompt(marker, mod))
		raw, reqErr := requestNotes(c, cfg, "Drafting release notes for "+mod.Name, "Drafted release notes for "+mod.Name, prompt)
		if reqErr != nil {
			if errors.Is(reqErr, context.DeadlineExceeded) {
				return "", stop("the release notes request for %s timed out after %s", mod.Name, ai.Timeout)
			}

			return "", stop("release notes for %s: %s", mod.Name, reqErr.Error())
		}
		item, parseErr := releasenotes.ParseModule(raw, mod.Name, numbers[mod.Name])
		if parseErr != nil {
			return "", stop("release notes for %s: %s", mod.Name, parseErr.Error())
		}
		parsed = append(parsed, item)
	}
	allNumbers := map[int]bool{}
	for _, set := range numbers {
		for n := range set {
			allNumbers[n] = true
		}
	}
	highlightPrompt := commit.Redact(releasenotes.HighlightsPrompt(marker, parsed))
	rawHighlights, reqErr := requestNotes(c, cfg, "Drafting release highlights", "Drafted release highlights", highlightPrompt)
	if reqErr != nil {
		if errors.Is(reqErr, context.DeadlineExceeded) {
			return "", stop("the release highlights request timed out after %s", ai.Timeout)
		}

		return "", stop("release highlights: %s", reqErr.Error())
	}
	highlights, parseErr := releasenotes.ParseHighlights(rawHighlights, allNumbers)
	if parseErr != nil {
		return "", stop("release highlights: %s", parseErr.Error())
	}
	assembled, err := json.MarshalIndent(releasenotes.ModelNotes{
		Highlights: highlights,
		Modules:    parsed,
	}, "", "  ")
	if err != nil {
		return "", stop("%s", err.Error())
	}
	notes, err := AcceptNotes(string(assembled), allowed, numbers, func(seed string) (string, error) {
		return c.TextInput("Edit release notes", nabat.WithEditor(), nabat.WithPrefill(seed))
	})
	if err != nil {
		return "", err
	}

	return releasenotes.Apply(notes, versions, doc)
}

// requestNotes runs one model call under its own spinner.
// A long notes request otherwise leaves the terminal looking idle.
func requestNotes(c *nabat.Context, cfg ai.Config, title, done, prompt string) (string, error) {
	var raw string
	var timedOut bool
	err := c.Spinner(func(sp *nabat.Spinner) error {
		genCtx, cancel := context.WithTimeout(c.Context(), ai.Timeout)
		defer cancel()
		text, genErr := ai.Generate(genCtx, cfg, prompt)
		raw = text
		timedOut = errors.Is(genCtx.Err(), context.DeadlineExceeded)
		if genErr != nil || timedOut {
			return genErr
		}
		// The finished line stays on screen, so it should not still say "Drafting".
		sp.SetText(done)

		return nil
	}, nabat.WithTitle(title))
	if timedOut {
		return raw, context.DeadlineExceeded
	}

	return raw, err
}

func keepPulls(pulls []github.Pull, cats []releasenotes.Category, ignore []string) []releasenotes.Pull {
	out := make([]releasenotes.Pull, 0, len(pulls))
	for _, pull := range pulls {
		title, ok := releasenotes.AssignCategory(pull.Labels, cats, ignore)
		if !ok {
			continue
		}
		out = append(out, releasenotes.Pull{
			Number:      pull.Number,
			Title:       pull.Title,
			Author:      pull.Author,
			URL:         pull.URL,
			Association: pull.Association,
			Labels:      pull.Labels,
			Category:    title,
		})
	}

	return out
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

func pullsForCommits(ctx context.Context, client *github.Client, shas []string) ([]github.Pull, error) {
	var out []github.Pull
	seen := map[int]bool{}
	for _, sha := range shas {
		page, err := client.Pulls(ctx, sha)
		if err != nil {
			return nil, err
		}
		for _, pull := range page {
			if seen[pull.Number] {
				continue
			}
			seen[pull.Number] = true
			out = append(out, pull)
		}
	}

	return out, nil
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

func publishModules(c *nabat.Context, cfg ai.Config, repo *git.Repository, state string, cp *Checkpoint) error {
	ctx := c.Context()
	for i := range cp.Plan.Modules {
		mod := &cp.Plan.Modules[i]
		sha := cp.Plan.Head
		message := ""
		if mod.NeedsCommit {
			committed, commitErr := commitModule(c, cfg, repo, state, cp, mod)
			if commitErr != nil {
				return commitErr
			}
			sha = committed
		}
		if mod.CommitSHA != "" {
			sha = mod.CommitSHA
		}
		tags, tagErr := repo.Tags(ctx)
		if tagErr != nil {
			return stop("%s", tagErr.Error())
		}
		prev, _ := LatestStable(tags, mod.Dir)
		lines, err := repo.Subjects(ctx, moduleRange(mod.Dir, prev), mod.Dir, 0)
		if err != nil {
			return stop("%s", err.Error())
		}
		message, err = ModuleMessage(mod.Dir, mod.Version, lines)
		if err != nil {
			return err
		}
		if mod.NeedsCommit {
			c.Println(message)
		}
		if err = TagAndPublish(ctx, repo, state, cp, mod, sha, message); err != nil {
			return err
		}
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%s", err.Error())
	}
	cp.Plan.Head = head

	return Save(state, cp)
}

func commitModule(c *nabat.Context, cfg ai.Config, repo *git.Repository, state string, cp *Checkpoint, mod *PlanModule) (string, error) {
	ctx := c.Context()
	moduleDir := filepath.Join(repo.Root(), mod.Dir)
	if err := TidyValidation(ctx, moduleDir, mod.Requires); err != nil {
		return "", stop("%s", err.Error())
	}
	result, err := TidyInPlace(ctx, repo, mod.Dir, mod.Requires)
	if err != nil {
		return "", stop("%s", err.Error())
	}
	diff, err := repo.DiffHEAD(ctx, result.Paths)
	if err != nil {
		restoreErr := Restore(filepath.Join(moduleDir, "go.mod"), result.OriginalMod, filepath.Join(moduleDir, "go.sum"), result.OriginalSum, result.SumExisted)

		return "", afterRestore(stop("%s", err.Error()), restoreErr)
	}
	c.Println(diff)
	prompt, err := DependencyPrompt(mod.Dir, result.Paths, diff)
	if err != nil {
		restoreErr := Restore(filepath.Join(moduleDir, "go.mod"), result.OriginalMod, filepath.Join(moduleDir, "go.sum"), result.OriginalSum, result.SumExisted)

		return "", afterRestore(err, restoreErr)
	}
	gen := func(genCtx context.Context, text string) (commit.Message, error) {
		return commit.Generate(genCtx, cfg, text)
	}
	message, ok, err := commit.Accept(c, commit.UI{}, mod.Dir, prompt, gen, len(mod.CommitPaths))
	if err != nil {
		return "", err
	}
	if !ok {
		restoreErr := Restore(filepath.Join(moduleDir, "go.mod"), result.OriginalMod, filepath.Join(moduleDir, "go.sum"), result.OriginalSum, result.SumExisted)

		return "", afterRestore(DeclinedCommit(cp), restoreErr)
	}
	mod.CommitMessage = message
	mod.CommitPaths = result.Paths
	if err = CommitRecorded(ctx, repo, state, cp, mod); err != nil {
		return "", err
	}

	return mod.CommitSHA, nil
}

func publishProject(ctx context.Context, repo *git.Repository, state string, cp *Checkpoint) error {
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%s", err.Error())
	}
	modules := make([]TagModule, 0, len(cp.Plan.Modules))
	for _, mod := range cp.Plan.Modules {
		modules = append(modules, TagModule{Name: mod.Dir, Version: mod.Version})
	}
	message, err := ProjectMessage(strings.TrimPrefix(cp.Plan.ProjectTag, "release-"), modules)
	if err != nil {
		return err
	}
	if err = CreateTag(ctx, repo, cp.Plan.ProjectTag, head, message); err != nil {
		return err
	}
	peeled, err := repo.Peel(ctx, cp.Plan.ProjectTag)
	if err != nil {
		return stop("%s", err.Error())
	}
	if peeled != head {
		return stop("%s points at %s. forge will not move it.", cp.Plan.ProjectTag, peeled)
	}
	cp.ProjectStep = "tagged"
	cp.Plan.Head = head
	if err = Save(state, cp); err != nil {
		return err
	}
	refspecs := []string{"refs/heads/" + cp.Plan.Branch, "refs/tags/" + cp.Plan.ProjectTag}
	if err = repo.PushAtomic(ctx, cp.Plan.Remote, refspecs); err != nil {
		return uncertainPush(cp.Plan.Remote)
	}
	branch, err := repo.RemoteBranch(ctx, cp.Plan.Remote, cp.Plan.Branch)
	if err != nil {
		return stop("%s", err.Error())
	}
	_, remotePeeled, err := repo.RemotePeeled(ctx, cp.Plan.Remote, cp.Plan.ProjectTag)
	if err != nil {
		return stop("%s", err.Error())
	}
	if err = pushConfirmed(branch, head, remotePeeled, head); err != nil {
		return err
	}
	cp.ProjectStep = "pushed"

	return Save(state, cp)
}
