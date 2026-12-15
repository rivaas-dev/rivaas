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
	"go/version"
	"strings"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/github"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

// aiTimeout marks a model call whose own deadline expired while the parent
// context was still healthy. Parent cancellation and parent deadlines are not
// wrapped in this type.
type aiTimeout struct{ err error }

func (e aiTimeout) Error() string {
	if e.err == nil {
		return context.DeadlineExceeded.Error()
	}
	return e.err.Error()
}

func (e aiTimeout) Unwrap() error { return e.err }

type pullLister interface {
	Pulls(ctx context.Context, sha string) ([]github.Pull, error)
}

func requestNotes(ctx context.Context, cfg ai.Config, prompt string, gen func(context.Context, ai.Config, string) (string, error)) (string, error) {
	req, cancel := context.WithTimeout(ctx, ai.Timeout)
	defer cancel()
	// cfg is a copy. Release notes and highlights both use low effort.
	// Providers that cannot accept it keep their adapter's current behavior.
	cfg.Effort = ai.EffortLow
	raw, err := gen(req, cfg, commit.Redact(prompt))
	return raw, classifyRequest(ctx, req, err)
}

// classifyRequest keeps four outcomes distinct:
// parent cancellation, parent deadline, the child AI timeout, and a provider error.
func classifyRequest(parent, child context.Context, err error) error {
	if perr := parent.Err(); perr != nil {
		if err == nil || errors.Is(err, perr) {
			if err == nil {
				return perr
			}
			return err
		}
		return fmt.Errorf("%w: %w", perr, err)
	}
	if errors.Is(child.Err(), context.DeadlineExceeded) {
		if err == nil {
			return aiTimeout{err: context.DeadlineExceeded}
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
		}
		return aiTimeout{err: err}
	}
	return err
}

func noteFailure(ctx context.Context, err error, timeout, other string) error {
	if ctx.Err() != nil {
		return stop("%w", err)
	}
	if _, ok := errors.AsType[aiTimeout](err); ok {
		return stop("%s: %w", timeout, err)
	}
	return stop("%s: %w", other, err)
}

func pullsForCommits(ctx context.Context, pulls pullLister, shas []string) ([]github.Pull, error) {
	var out []github.Pull
	seen := map[int]bool{}
	for _, sha := range shas {
		page, err := pulls.Pulls(ctx, sha)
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

func runPhase(c *nabat.Context, total int, title, done string, step func(context.Context, int, *nabat.Progress) error) error {
	if total == 0 {
		return nil
	}
	return c.Progress(total, func(ctx context.Context, p *nabat.Progress) error {
		for i := range total {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := step(ctx, i, p); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			p.Increment()
		}
		return nil
	}, nabat.WithTitle(title), nabat.WithSuccessMessage(done),
		nabat.WithProgressWidth(59),
		nabat.WithProgressFillCharacters(nabat.ProgressFillFullBlock, nabat.ProgressEmptyLight))
}

func gatherOne(ctx context.Context, repo *git.Repository, pulls pullLister, mod PlanModule, shas []string, latest string, subjects []string, byPath map[string]ModuleFile, cats []releasenotes.Category, ignore []string) (releasenotes.PromptModule, []releasenotes.Pull, map[int]bool, error) {
	page, err := pullsForCommits(ctx, pulls, shas)
	if err != nil {
		return releasenotes.PromptModule{}, nil, nil, stop("%w", err)
	}
	kept := keepPulls(page, cats, ignore)
	numbers := map[int]bool{}
	var block strings.Builder
	for _, pull := range kept {
		fmt.Fprintf(&block, "#%d %s\n", pull.Number, pull.Title)
		numbers[pull.Number] = true
	}
	diff, err := repo.DiffRange(ctx, moduleRange(mod.Dir, latest), mod.Dir)
	if err != nil {
		return releasenotes.PromptModule{}, nil, nil, stop("%w", err)
	}
	return releasenotes.PromptModule{
		Name:     mod.Dir,
		Previous: latest,
		Version:  mod.Version,
		Requires: requireLines(mod.Requires, byPath),
		Commits:  strings.Join(subjects, "\n"),
		Diff:     diff,
		Pulls:    block.String(),
	}, kept, numbers, nil
}

func countNoun(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func phaseDetail(name string, index, total int, action string) string {
	return fmt.Sprintf("%s · %d / %d · %s", name, index+1, total, action)
}

func unionNumbers(numbers map[string]map[int]bool) map[int]bool {
	all := map[int]bool{}
	for _, set := range numbers {
		for n := range set {
			all[n] = true
		}
	}
	return all
}

func draftRelease(c *nabat.Context, cfg ai.Config, repo *git.Repository, modules []PlanModule, subjects, shas map[string][]string, latest map[string]string, byPath map[string]ModuleFile, cats []releasenotes.Category, ignore []string, goNote string, doc releasenotes.Document, pulls pullLister, gen func(context.Context, ai.Config, string) (string, error)) (releasenotes.DraftResult, map[string]map[int]bool, error) {
	var rawMarker [4]byte
	if _, err := rand.Read(rawMarker[:]); err != nil {
		return releasenotes.DraftResult{}, nil, err
	}
	marker := fmt.Sprintf("RIVAAS_DATA_%x", rawMarker)
	allowed := make([]string, 0, len(modules))
	versions := map[string]string{}
	numbers := map[string]map[int]bool{}
	promptModules := make([]releasenotes.PromptModule, 0, len(modules))
	var aggregate []releasenotes.Pull
	seenPull := map[int]bool{}
	err := runPhase(c, len(modules), "Gathering release data", "Gathered release data for "+countNoun(len(modules), "module", "modules"), func(ctx context.Context, i int, p *nabat.Progress) error {
		mod := modules[i]
		p.SetDetail(phaseDetail(mod.Dir, i, len(modules), "Reading pull requests and diff"))
		promptMod, kept, moduleNumbers, gatherErr := gatherOne(ctx, repo, pulls, mod, shas[mod.Path], latest[mod.Path], subjects[mod.Path], byPath, cats, ignore)
		if gatherErr != nil {
			return gatherErr
		}
		allowed = append(allowed, mod.Dir)
		versions[mod.Dir] = mod.Version
		numbers[mod.Dir] = moduleNumbers
		for _, pull := range kept {
			aggregate = uniquePulls(aggregate, seenPull, pull)
		}
		promptMod.GoNote = goNote
		promptModules = append(promptModules, promptMod)
		return nil
	})
	if err != nil {
		return releasenotes.DraftResult{}, nil, err
	}
	doc.Pulls = aggregate
	doc.NewContributors = newContributors(aggregate)
	parsed := make([]releasenotes.ModelModule, 0, len(promptModules))
	err = runPhase(c, len(promptModules)+1, "Generating release notes", "Generated release note drafts", func(ctx context.Context, i int, p *nabat.Progress) error {
		if i == len(promptModules) {
			p.SetDetail(phaseDetail("Highlights", i, len(promptModules)+1, "Summarizing the release"))
			raw, reqErr := requestNotes(ctx, cfg, releasenotes.HighlightsPrompt(marker, parsed), gen)
			if reqErr != nil {
				return noteFailure(ctx, reqErr, fmt.Sprintf("the release highlights request timed out after %s", ai.Timeout), "release highlights")
			}
			highlights, parseErr := releasenotes.ParseHighlights(raw, unionNumbers(numbers))
			if parseErr != nil {
				return stop("release highlights: %w", parseErr)
			}
			doc.Highlights = releasenotes.DropCopiedHighlights(highlights, parsed)
			return nil
		}
		mod := promptModules[i]
		p.SetDetail(phaseDetail(mod.Name, i, len(promptModules)+1, "Drafting module notes"))
		raw, reqErr := requestNotes(ctx, cfg, releasenotes.ModulePrompt(marker, mod), gen)
		if reqErr != nil {
			return noteFailure(ctx, reqErr, fmt.Sprintf("the release notes request for %s timed out after %s", mod.Name, ai.Timeout), "release notes for "+mod.Name)
		}
		item, parseErr := releasenotes.ParseModule(raw, mod.Name, numbers[mod.Name])
		if parseErr != nil {
			return stop("release notes for %s: %w", mod.Name, parseErr)
		}
		parsed = append(parsed, item)
		return nil
	})
	if err != nil {
		return releasenotes.DraftResult{}, nil, err
	}
	assembled, err := json.MarshalIndent(releasenotes.ModelNotes{Highlights: doc.Highlights, Modules: parsed}, "", "  ")
	if err != nil {
		return releasenotes.DraftResult{}, nil, stop("assemble release notes: %w", err)
	}
	accepted, err := AcceptNotes(string(assembled), allowed, numbers, func(seed string) (string, error) {
		return c.TextInput("Edit release notes", nabat.WithEditor(), nabat.WithPrefill(seed))
	})
	if err != nil {
		return releasenotes.DraftResult{}, nil, err
	}
	drafted, err := releasenotes.ApplyDraft(accepted, versions, doc)
	if err != nil {
		return releasenotes.DraftResult{}, nil, stop("%w", err)
	}
	return drafted, numbers, nil
}

func goDirective(raw string) (string, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "go"))
	parts := strings.Split(raw, ".")
	for _, part := range parts {
		if part == "" {
			return "", fmt.Errorf("invalid go version %q", raw)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return "", fmt.Errorf("invalid go version %q", raw)
			}
		}
	}
	switch len(parts) {
	case 2:
		return "go" + parts[0] + "." + parts[1] + ".0", nil
	case 3:
		return "go" + raw, nil
	default:
		return "", fmt.Errorf("invalid go version %q", raw)
	}
}

func goIncreased(next, prev string) (bool, error) {
	n, err := goDirective(next)
	if err != nil {
		return false, err
	}
	p, err := goDirective(prev)
	if err != nil {
		return false, err
	}
	if !version.IsValid(n) || !version.IsValid(p) {
		return false, fmt.Errorf("invalid go version")
	}
	return version.Compare(n, p) > 0, nil
}

type goFact struct {
	Dir  string
	Kind string
	Next string
}

func formatGoFacts(facts []goFact) (info, warnings []string) {
	info = groupGoFacts(facts, "initial", "Requires Go %s or later: %s.")
	warnings = append(groupGoFacts(facts, "go", "Planned Go requirement: %s or later (%s)."), groupGoFacts(facts, "toolchain", "Planned toolchain: %s (%s).")...)
	return info, warnings
}

func groupGoFacts(facts []goFact, kind, format string) []string {
	var order []string
	dirs := map[string][]string{}
	for _, fact := range facts {
		if fact.Kind != kind {
			continue
		}
		if _, ok := dirs[fact.Next]; !ok {
			order = append(order, fact.Next)
		}
		dirs[fact.Next] = append(dirs[fact.Next], fact.Dir)
	}
	lines := make([]string, 0, len(order))
	for _, next := range order {
		lines = append(lines, fmt.Sprintf(format, next, strings.Join(dirs[next], ", ")))
	}
	return lines
}
