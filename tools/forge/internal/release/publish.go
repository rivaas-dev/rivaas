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
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/commit"
	"rivaas.dev/tools/forge/internal/git"
	"rivaas.dev/tools/forge/internal/github"
	"rivaas.dev/tools/forge/internal/releasenotes"
)

// publisher is the Git surface used once publication has started.
type publisher interface {
	CommitFiles(ctx context.Context, message string, add, commit []string) (string, error)
	TagExists(ctx context.Context, name string) (bool, error)
	AnnotatedTag(ctx context.Context, name, sha, message string) error
	Peel(ctx context.Context, tag string) (string, error)
	PushAtomic(ctx context.Context, remote string, refspecs []string) error
	RemoteBranch(ctx context.Context, remote, branch string) (string, error)
	RemotePeeled(ctx context.Context, remote, tag string) (string, string, error)
	Head(ctx context.Context) (string, error)
}

// errNotesRejected is the second failed notes edit.
//
//nolint:staticcheck // ST1005: the release transcript uses this sentence.
var errNotesRejected = errors.New("Release notes were not accepted. Nothing was tagged.")

// DependencyPrompt is the commit prompt for a dependency update.
func DependencyPrompt(dir string, files []string, diff string) (string, error) {
	return commit.Prompt(dir, files, diff)
}

// AcceptNotes validates model JSON, allows one edit, and then stops.
func validateNotes(raw string, allowed []string, numbers map[string]map[int]bool) (releasenotes.ModelNotes, error) {
	notes, err := releasenotes.Validate(raw, allowed, numbers)
	if err != nil {
		return releasenotes.ModelNotes{}, err
	}
	if err = releasenotes.CheckHighlightNumbers(notes.Highlights, unionNumbers(numbers)); err != nil {
		return releasenotes.ModelNotes{}, err
	}
	return notes, nil
}

func AcceptNotes(raw string, allowed []string, numbers map[string]map[int]bool, edit func(string) (string, error)) (releasenotes.ModelNotes, error) {
	notes, err := validateNotes(raw, allowed, numbers)
	if err == nil {
		return notes, nil
	}
	next, editErr := edit(raw)
	if editErr != nil {
		return releasenotes.ModelNotes{}, &ExitError{Code: 3, Err: errNotesRejected}
	}
	notes, err = validateNotes(next, allowed, numbers)
	if err != nil {
		return releasenotes.ModelNotes{}, &ExitError{Code: 3, Err: errNotesRejected}
	}

	return notes, nil
}

// CommitRecorded saves the approved message and paths, then commits.
// A CommitFiles error does not claim that no commit was created.
func CommitRecorded(ctx context.Context, repo publisher, path string, cp *Checkpoint, mod *PlanModule) (attempted bool, err error) {
	if err = Save(path, cp); err != nil {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	sha, err := repo.CommitFiles(ctx, mod.CommitMessage, mod.CommitPaths, mod.CommitPaths)
	if err != nil {
		return true, uncertainCommit(mod.Dir, err)
	}
	if sha == "" {
		return true, uncertainCommit(mod.Dir, nil)
	}
	mod.Step = StepCommitted
	mod.CommitSHA = sha
	if err = Save(path, cp); err != nil {
		return true, fmt.Errorf("dependency commit %s for %s is in git. the checkpoint was not saved: %w", sha, mod.Dir, err)
	}
	return true, nil
}

func uncertainCommit(dir string, cause error) error {
	text := fmt.Sprintf("The commit for %s may have been created. Forge will not create another. Inspect git status and git log -1.", dir)
	if cause == nil {
		return stop("%s", text)
	}
	return stop("%s: %w", text, cause)
}

// CreateTag creates an annotated tag. An existing tag is not moved.
func CreateTag(ctx context.Context, repo publisher, name, sha, message string) error {
	exists, err := repo.TagExists(ctx, name)
	if err != nil {
		return stop("%w", err)
	}
	if exists {
		return stop("tag %s already exists. forge will not move it.", name)
	}
	if err = repo.AnnotatedTag(ctx, name, sha, message); err != nil {
		return stop("the tag %s may have been created. forge will not create another: %w", name, err)
	}

	return nil
}

// TagAndPublish tags, pushes, checks the remote branch and peeled tag, then downloads.
// A failed check does not advance the step and does not move the tag.
func TagAndPublish(ctx context.Context, repo publisher, path string, cp *Checkpoint, mod *PlanModule, sha, message string) error {
	if mod.Step == StepApproved || mod.Step == StepCommitted {
		if err := CreateTag(ctx, repo, mod.Tag, sha, message); err != nil {
			return err
		}
		peeled, err := repo.Peel(ctx, mod.Tag)
		if err != nil {
			return stop("%w", err)
		}
		if peeled != sha {
			return stop("%s points at %s. forge will not move it.", mod.Tag, peeled)
		}
		mod.Step = StepTagged
		mod.TagSHA = sha
		if err = Save(path, cp); err != nil {
			return err
		}
	}
	if mod.Step == StepTagged {
		refspecs := []string{"refs/heads/" + cp.Plan.Branch, "refs/tags/" + mod.Tag}
		if err := repo.PushAtomic(ctx, cp.Plan.Remote, refspecs); err != nil {
			return unconfirmed(mod.Tag, cp.Plan.Remote, err)
		}
		head, err := repo.Head(ctx)
		if err != nil {
			return unconfirmed(mod.Tag, cp.Plan.Remote, err)
		}
		branch, err := repo.RemoteBranch(ctx, cp.Plan.Remote, cp.Plan.Branch)
		if err != nil {
			return unconfirmed(mod.Tag, cp.Plan.Remote, err)
		}
		_, peeled, err := repo.RemotePeeled(ctx, cp.Plan.Remote, mod.Tag)
		if err != nil {
			return unconfirmed(mod.Tag, cp.Plan.Remote, err)
		}
		if err = pushConfirmed(branch, head, peeled, sha); err != nil {
			return unconfirmed(mod.Tag, cp.Plan.Remote, err)
		}
		mod.Step = StepPushed
		if err = Save(path, cp); err != nil {
			return err
		}
	}
	if mod.Step == StepPushed {
		if err := Download(ctx, mod.Path, mod.Version); err != nil {
			return err
		}
		mod.Step = StepDownloaded

		return Save(path, cp)
	}

	return nil
}

// pushConfirmed checks the remote branch against the local branch HEAD and the
// peeled tag against the commit the tag was meant to name. Those two commits
// differ when an earlier module in this release created a dependency commit.
func pushConfirmed(branch, branchWant, peeled, tagWant string) error {
	if branch != branchWant || peeled != tagWant {
		return fmt.Errorf("remote branch is %s, want %s; peeled tag is %s, want %s", branch, branchWant, peeled, tagWant)
	}
	return nil
}

func unconfirmed(tag, remote string, cause error) error {
	return stop("push of %s to %s was not confirmed: %w", tag, remote, cause)
}

// FinishDraft records the draft URL and deletes the checkpoint only after that.
// remove nil means Remove. The URL is not included in a save or delete error.
func FinishDraft(path string, cp *Checkpoint, url string, draftErr error, remove func(string) error) error {
	if draftErr != nil {
		return draftErr
	}
	if remove == nil {
		remove = Remove
	}
	cp.DraftURL = url
	cp.ProjectStep = "drafted"
	if err := Save(path, cp); err != nil {
		return err
	}
	if err := remove(path); err != nil {
		return stop("delete %s: %w", path, err)
	}
	return nil
}

// DeclinedCommit reports that no commit was created.
func DeclinedCommit() error {
	return stop("%s", "no commit was created.")
}

type draftFn func(ctx context.Context, token, tag, sha, name, notes string) (string, error)

func githubDraft(ctx context.Context, token, tag, sha, name, notes string) (string, error) {
	client, err := github.New(token)
	if err != nil {
		return "", stop("%w", err)
	}
	return client.Draft(ctx, tag, sha, name, notes)
}

func publishLoaded(c *nabat.Context, repo *git.Repository, state, token string, cp *Checkpoint, view reviewData, gen commit.Generator, ui commit.UI, draft draftFn, remove func(string) error) error {
	ctx := c.Context()
	pubErr := publishModules(c, repo, state, cp, view, gen, ui)
	if pubErr == nil {
		pubErr = publishProject(ctx, repo, state, cp, view.ProjectMessage)
	}
	if pubErr == nil {
		url, err := draft(ctx, token, cp.Plan.ProjectTag, cp.Plan.Head, cp.Plan.ProjectName, cp.Plan.Notes)
		if err != nil {
			pubErr = FinishDraft(state, cp, "", err, remove)
		} else if pubErr = FinishDraft(state, cp, url, nil, remove); pubErr == nil {
			c.Success("Draft", "url", url)
		}
	}
	return withPublic(cp, pubErr)
}

func withPublic(cp *Checkpoint, err error) error {
	if err == nil || cp == nil {
		return err
	}
	var public []string
	for _, mod := range cp.Plan.Modules {
		if mod.Step == StepPushed || mod.Step == StepDownloaded {
			public = append(public, mod.Tag)
		}
	}
	if cp.ProjectStep == "pushed" || cp.ProjectStep == "drafted" {
		public = append(public, cp.Plan.ProjectTag)
	}
	if cp.DraftURL != "" {
		err = fmt.Errorf("%w. draft: %s", err, cp.DraftURL)
	}
	if len(public) == 0 {
		return fmt.Errorf("%w. running forge release again prints the checkpoint report and stops", err)
	}
	return fmt.Errorf("%w. already public: %s. those tags were not deleted. running forge release again prints the checkpoint report and stops", err, strings.Join(public, ", "))
}

func publishModules(c *nabat.Context, repo *git.Repository, state string, cp *Checkpoint, view reviewData, gen commit.Generator, ui commit.UI) error {
	ctx := c.Context()
	for i := range cp.Plan.Modules {
		m := &cp.Plan.Modules[i]
		file, ok := view.Files[m.Path]
		if !ok {
			return stop("unknown planned module %s", m.Path)
		}
		if err := checkUpstreams(file, cp.Plan.Modules); err != nil {
			return stop("%w", err)
		}
		target := cp.Plan.Head
		message := view.Messages[m.Dir]
		if m.NeedsCommit {
			sha, err := commitModule(c, repo, state, cp, m, gen, ui)
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			target = sha
			message, err = committedTagMessage(ctx, repo, m, view.Previous[m.Path], sha)
			if err != nil {
				return err
			}
			c.Println(message)
		}
		if target == "" || strings.TrimSpace(message) == "" {
			return stop("incomplete tag for %s", m.Dir)
		}
		if err := TagAndPublish(ctx, repo, state, cp, m, target, message); err != nil {
			return err
		}
		if m.Step != StepDownloaded {
			return stop("publication incomplete for %s", m.Tag)
		}
	}
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("read HEAD: %w", err)
	}
	cp.Plan.Head = head
	return Save(state, cp)
}

func checkUpstreams(file ModuleFile, modules []PlanModule) error {
	for _, upstream := range modules {
		if _, required := file.Requires[upstream.Path]; !required {
			continue
		}
		if upstream.Step != StepDownloaded {
			return fmt.Errorf("%s is waiting for %s", file.Dir, upstream.Tag)
		}
	}
	return nil
}

func commitModule(c *nabat.Context, repo *git.Repository, state string, cp *Checkpoint, mod *PlanModule, gen commit.Generator, ui commit.UI) (sha string, err error) {
	ctx := c.Context()
	moduleDir := filepath.Join(repo.Root(), mod.Dir)
	if err = TidyValidation(ctx, moduleDir, mod.Requires); err != nil {
		return "", stop("%w", err)
	}
	result, err := TidyInPlace(ctx, repo, mod.Dir, mod.Requires)
	if err != nil {
		return "", stop("%w", err)
	}
	attempted := false
	defer func() {
		if err != nil && !attempted {
			restoreErr := Restore(filepath.Join(moduleDir, "go.mod"), result.OriginalMod,
				filepath.Join(moduleDir, "go.sum"), result.OriginalSum, result.SumExisted)
			err = afterRestore(err, restoreErr)
		}
	}()
	if len(result.Paths) == 0 {
		return "", stop("%s has no dependency diff", mod.Dir)
	}
	full, input, err := dependencyDiff(ctx, repo, result.Paths, result.Changes)
	if err != nil {
		return "", stop("%w", err)
	}
	if err = c.Highlight(full, "diff"); err != nil {
		return "", err
	}
	prompt, err := DependencyPrompt(mod.Dir, result.Paths, input)
	if err != nil {
		return "", err
	}
	message, ok, err := commit.Accept(c, ui, mod.Dir, prompt, gen, len(result.Paths))
	if err != nil {
		return "", stop("%w", err)
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if !ok {
		return "", DeclinedCommit()
	}
	parent, err := repo.Head(ctx)
	if err != nil {
		return "", stop("%w", err)
	}
	mod.CommitMessage, mod.CommitPaths = message, result.Paths
	attempted, err = CommitRecorded(ctx, repo, state, cp, mod)
	if err != nil {
		return "", err
	}
	if mod.Step != StepCommitted || mod.CommitSHA == "" {
		return "", stop("missing dependency commit for %s", mod.Dir)
	}
	if err = verifyCommittedModule(ctx, repo, mod, mod.CommitSHA, parent); err != nil {
		return "", err
	}
	return mod.CommitSHA, nil
}

func dependencyDiff(ctx context.Context, repo *git.Repository, paths []string, changes []git.Change) (string, string, error) {
	byPath := map[string]git.Change{}
	for _, ch := range changes {
		byPath[ch.Path] = ch
	}
	var b strings.Builder
	for _, path := range paths {
		ch, ok := byPath[path]
		if !ok || ch.Kind == "skip" || ch.Kind == "unmerged" {
			return "", "", fmt.Errorf("missing status for %s", path)
		}
		var text string
		var err error
		switch ch.Kind {
		case "untracked":
			text, err = repo.DiffUntracked(ctx, path)
		case "deleted", "staged", "unstaged", "both", "renamed":
			text, err = repo.DiffHEAD(ctx, []string{path})
		default:
			return "", "", fmt.Errorf("unexpected status %s for %s", ch.Kind, path)
		}
		if err != nil {
			return "", "", err
		}
		b.WriteString(text)
	}
	full := b.String()
	if strings.TrimSpace(commit.Redact(full)) == "" {
		return "", "", fmt.Errorf("empty dependency diff")
	}
	return full, commit.BoundDiff(full), nil
}

func verifyCommittedModule(ctx context.Context, repo *git.Repository, mod *PlanModule, sha, parent string) error {
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if head != sha {
		return stop("HEAD is %s, want dependency commit %s", head, sha)
	}
	parents, err := repo.CommitParents(ctx, sha)
	if err != nil {
		return stop("%w", err)
	}
	if len(parents) != 1 || parents[0] != parent {
		return stop("dependency commit %s for %s has parents %s, want %s", sha, mod.Dir, strings.Join(parents, ", "), parent)
	}
	changed, err := repo.DiffTreePaths(ctx, parent, sha)
	if err != nil {
		return stop("%w", err)
	}
	if !samePaths(changed, mod.CommitPaths) {
		return stop("dependency commit %s for %s changed %s, want %s", sha, mod.Dir, strings.Join(changed, ", "), strings.Join(mod.CommitPaths, ", "))
	}
	path := filepath.Join(mod.Dir, "go.mod")
	updated, err := repo.Blob(ctx, sha, path)
	if err != nil {
		return stop("%w", err)
	}
	original, err := repo.Blob(ctx, parent, path)
	if err != nil {
		return stop("%w", err)
	}
	if err = VerifyKeeps(updated, original, mod.Requires); err != nil {
		return stop("%w", err)
	}
	return nil
}

func samePaths(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[string]int{}
	for _, path := range got {
		seen[filepath.ToSlash(path)]++
	}
	for _, path := range want {
		key := filepath.ToSlash(path)
		seen[key]--
		if seen[key] < 0 {
			return false
		}
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func committedTagMessage(ctx context.Context, repo *git.Repository, mod *PlanModule, previous, sha string) (string, error) {
	spec := ""
	if previous != "" {
		spec = mod.Dir + "/" + previous + ".." + sha
	}
	subjects, err := repo.Subjects(ctx, spec, mod.Dir, 0)
	if err != nil {
		return "", stop("%w", err)
	}
	return ModuleMessage(mod.Dir, mod.Version, subjects)
}

func publishProject(ctx context.Context, repo *git.Repository, state string, cp *Checkpoint, message string) error {
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("read HEAD: %w", err)
	}
	if err = CreateTag(ctx, repo, cp.Plan.ProjectTag, head, message); err != nil {
		return err
	}
	peeled, err := repo.Peel(ctx, cp.Plan.ProjectTag)
	if err != nil {
		return stop("%w", err)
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
		return unconfirmed(cp.Plan.ProjectTag, cp.Plan.Remote, err)
	}
	branch, err := repo.RemoteBranch(ctx, cp.Plan.Remote, cp.Plan.Branch)
	if err != nil {
		return unconfirmed(cp.Plan.ProjectTag, cp.Plan.Remote, err)
	}
	_, remotePeeled, err := repo.RemotePeeled(ctx, cp.Plan.Remote, cp.Plan.ProjectTag)
	if err != nil {
		return unconfirmed(cp.Plan.ProjectTag, cp.Plan.Remote, err)
	}
	if err = pushConfirmed(branch, head, remotePeeled, head); err != nil {
		return unconfirmed(cp.Plan.ProjectTag, cp.Plan.Remote, err)
	}
	cp.ProjectStep = "pushed"
	return Save(state, cp)
}
