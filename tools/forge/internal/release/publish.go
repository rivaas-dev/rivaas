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
	"strings"

	"rivaas.dev/tools/forge/internal/commit"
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
func AcceptNotes(raw string, allowed []string, numbers map[string]map[int]bool, edit func(string) (string, error)) (releasenotes.ModelNotes, error) {
	notes, err := releasenotes.Validate(raw, allowed, numbers)
	if err == nil {
		return notes, nil
	}
	next, editErr := edit(raw)
	if editErr != nil {
		return releasenotes.ModelNotes{}, &ExitError{Code: 3, Err: errNotesRejected}
	}
	notes, err = releasenotes.Validate(next, allowed, numbers)
	if err != nil {
		return releasenotes.ModelNotes{}, &ExitError{Code: 3, Err: errNotesRejected}
	}

	return notes, nil
}

// CommitRecorded saves the approved message and paths, then commits.
// A CommitFiles error does not claim that no commit was created.
func CommitRecorded(ctx context.Context, repo publisher, path string, cp *Checkpoint, mod *PlanModule) error {
	if err := Save(path, cp); err != nil {
		return err
	}
	sha, err := repo.CommitFiles(ctx, mod.CommitMessage, mod.CommitPaths, mod.CommitPaths)
	if err != nil {
		return uncertainCommit(mod.Dir)
	}
	mod.Step = StepCommitted
	mod.CommitSHA = sha

	return Save(path, cp)
}

func uncertainCommit(dir string) error {
	//nolint:staticcheck // ST1005: the release transcript uses this sentence.
	return stop("The commit for %s may have been created. Forge will not create another. Inspect git status and git log -1.", dir)
}

// CreateTag creates an annotated tag. An existing tag is not moved.
func CreateTag(ctx context.Context, repo publisher, name, sha, message string) error {
	exists, err := repo.TagExists(ctx, name)
	if err != nil {
		return stop("%s", err.Error())
	}
	if exists {
		return stop("tag %s already exists. forge will not move it.", name)
	}
	if err = repo.AnnotatedTag(ctx, name, sha, message); err != nil {
		return stop("the tag %s may have been created. forge will not create another.", name)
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
			return stop("%s", err.Error())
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
			return uncertainPush(cp.Plan.Remote)
		}
		head, err := repo.Head(ctx)
		if err != nil {
			return stop("%s", err.Error())
		}
		branch, err := repo.RemoteBranch(ctx, cp.Plan.Remote, cp.Plan.Branch)
		if err != nil {
			return stop("%s", err.Error())
		}
		_, peeled, err := repo.RemotePeeled(ctx, cp.Plan.Remote, mod.Tag)
		if err != nil {
			return stop("%s", err.Error())
		}
		if err = pushConfirmed(branch, head, peeled, sha); err != nil {
			return err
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
		return stop("%s", "the remote branch or peeled tag does not match. forge will not push again.")
	}

	return nil
}

func uncertainPush(remote string) error {
	//nolint:staticcheck // ST1005: the release transcript uses this sentence.
	return stop("The push to %s may have reached the remote. Forge will not push again.", remote)
}

// FinishDraft records the draft URL and deletes the checkpoint only after that.
func FinishDraft(path string, cp *Checkpoint, url string, draftErr error) error {
	if draftErr != nil {
		return draftErr
	}
	cp.DraftURL = url
	cp.ProjectStep = "drafted"
	if err := Save(path, cp); err != nil {
		return err
	}
	if err := Remove(path); err != nil {
		return stop("the draft exists at %s. delete %s.", url, path)
	}

	return nil
}

// DeclinedCommit restores nothing here. The caller restores module bytes
// only when CommitFiles was not called.
func DeclinedCommit(cp *Checkpoint) error {
	var published []string
	for _, mod := range cp.Plan.Modules {
		if mod.Step == StepTagged || mod.Step == StepPushed || mod.Step == StepDownloaded {
			published = append(published, mod.Tag)
		}
	}
	if len(published) == 0 {
		return stop("%s", "no commit was created.")
	}

	return stop("no commit was created. already published: %s. those tags were not deleted.", strings.Join(published, ", "))
}
