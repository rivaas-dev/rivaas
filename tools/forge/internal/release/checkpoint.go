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

//nolint:gosec // G304: the path is the git common-dir checkpoint.
package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/github"
)

// gitView is the Git surface a release uses. Report only reads.
// CommitFiles, AnnotatedTag, and PushAtomic are on the interface so a test
// fake can fail if a report calls them.
type gitView interface {
	ReleaseState(ctx context.Context) (string, error)
	Head(ctx context.Context) (string, error)
	Peel(ctx context.Context, tag string) (string, error)
	RemoteBranch(ctx context.Context, remote, branch string) (string, error)
	RemotePeeled(ctx context.Context, remote, tag string) (string, string, error)
	CommitFiles(ctx context.Context, message string, add, commit []string) (string, error)
	AnnotatedTag(ctx context.Context, name, sha, message string) error
	PushAtomic(ctx context.Context, remote string, refspecs []string) error
}

// Step is the last confirmed publication step for one module.
type Step string

const (
	StepApproved   Step = "approved"
	StepCommitted  Step = "committed"
	StepTagged     Step = "tagged"
	StepPushed     Step = "pushed"
	StepDownloaded Step = "downloaded"
)

// Plan is the release the maintainer approved.
type Plan struct {
	Remote      string       `json:"remote"`
	Branch      string       `json:"branch"`
	Head        string       `json:"head"`
	ProjectTag  string       `json:"projectTag"`
	ProjectName string       `json:"projectName"`
	Notes       string       `json:"notes"`
	Modules     []PlanModule `json:"modules"`
}

// PlanModule is one module in the approved release.
type PlanModule struct {
	Path          string            `json:"path"`
	Dir           string            `json:"dir"`
	Version       string            `json:"version"`
	Tag           string            `json:"tag"`
	NeedsCommit   bool              `json:"needsCommit"`
	Requires      map[string]string `json:"requires,omitempty"`
	CommitMessage string            `json:"commitMessage,omitempty"`
	CommitPaths   []string          `json:"commitPaths,omitempty"`
	Step          Step              `json:"step"`
	CommitSHA     string            `json:"commitSha,omitempty"`
	TagSHA        string            `json:"tagSha,omitempty"`
}

// Checkpoint is the progress file for one release.
type Checkpoint struct {
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Plan        Plan      `json:"plan"`
	ProjectStep string    `json:"projectStep"`
	DraftURL    string    `json:"draftUrl,omitempty"`
}

// Create writes the checkpoint exclusively. Every module starts at approved.
func Create(path string, plan Plan) error {
	now := time.Now().UTC()
	for i := range plan.Modules {
		plan.Modules[i].Step = StepApproved
	}
	cp := Checkpoint{CreatedAt: now, UpdatedAt: now, Plan: plan}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return ErrExclusive
		}

		return err
	}
	if _, err = f.Write(body); err != nil {
		return closeFile(f, err)
	}
	if err = f.Sync(); err != nil {
		return closeFile(f, err)
	}

	return f.Close()
}

// Save replaces the checkpoint via a temporary file in the same directory.
func Save(path string, cp *Checkpoint) error {
	cp.UpdatedAt = time.Now().UTC()
	body, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(body); err != nil {
		return closeFile(f, err)
	}
	if err = f.Sync(); err != nil {
		return closeFile(f, err)
	}
	if err = f.Close(); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}

// Load reads a checkpoint.
func Load(path string) (Checkpoint, error) {
	body, err := os.ReadFile(path) //nolint:gosec // G304: path is the git common-dir checkpoint
	if err != nil {
		return Checkpoint{}, err
	}
	var cp Checkpoint
	if err = json.Unmarshal(body, &cp); err != nil {
		return Checkpoint{}, err
	}

	return cp, nil
}

// Remove deletes the checkpoint.
func Remove(path string) error {
	return os.Remove(path)
}

// Exists reports whether a checkpoint file is present.
func Exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// Report prints a read-only summary and returns exit code 3.
// It does not create tags, commits, or pushes.
func Report(c *nabat.Context, repo gitView, cp Checkpoint) error {
	ctx := c.Context()
	path, pathErr := repo.ReleaseState(ctx)
	if pathErr != nil {
		return stop("%s", pathErr.Error())
	}
	c.Error(fmt.Sprintf("An unfinished release is recorded at %s.", path))
	c.Error("Forge will not continue it.")
	reportBranch(c, repo, cp)
	for _, mod := range cp.Plan.Modules {
		c.Println(fmt.Sprintf("%s %s: confirmed step is %s.", mod.Dir, mod.Version, mod.Step))
		if mod.Tag == "" || mod.TagSHA == "" {
			c.Println(fmt.Sprintf("%s has no confirmed tag.", mod.Dir))
			continue
		}
		reportLocalTag(c, repo, mod)
		if mod.Step == StepTagged || mod.Step == StepPushed || mod.Step == StepDownloaded {
			reportRemoteTag(c, repo, cp, mod)
		}
	}
	c.Println(reportDraft(ctx, cp))
	c.Println("Remaining work:")
	for _, mod := range cp.Plan.Modules {
		if mod.Step != StepDownloaded {
			c.Println("  " + mod.Tag)
		}
	}
	if cp.ProjectStep != "pushed" && cp.ProjectStep != "drafted" {
		c.Println("  " + cp.Plan.ProjectTag)
	}
	if cp.ProjectStep != "drafted" {
		c.Println("  GitHub draft")
	}
	c.Println(fmt.Sprintf("Finish the remaining Git and GitHub work by hand. When the draft exists, delete %s. The next forge release starts only after that file is gone.", path))

	//nolint:staticcheck // ST1005: the release transcript uses this sentence.
	return stop("%s", "Forge will not continue it.")
}

func reportBranch(c *nabat.Context, repo gitView, cp Checkpoint) {
	head, headErr := repo.Head(c.Context())
	branch, branchErr := repo.RemoteBranch(c.Context(), cp.Plan.Remote, cp.Plan.Branch)
	switch {
	case branchErr != nil:
		c.Println(fmt.Sprintf("Remote branch %s/%s could not be read.", cp.Plan.Remote, cp.Plan.Branch))
	case headErr != nil:
		c.Println(fmt.Sprintf("Remote branch %s/%s is %s. Local HEAD could not be read.", cp.Plan.Remote, cp.Plan.Branch, branch))
	case branch == head:
		c.Println(fmt.Sprintf("Remote branch %s/%s matches local HEAD %s.", cp.Plan.Remote, cp.Plan.Branch, head))
	default:
		c.Println(fmt.Sprintf("Remote branch %s/%s is %s. Local HEAD is %s.", cp.Plan.Remote, cp.Plan.Branch, branch, head))
	}
}

func reportLocalTag(c *nabat.Context, repo gitView, mod PlanModule) {
	peeled, err := repo.Peel(c.Context(), mod.Tag)
	if err != nil || peeled == "" {
		c.Println(fmt.Sprintf("%s was recorded as tagged. The local tag was not found.", mod.Tag))

		return
	}
	if peeled == mod.TagSHA {
		c.Println(fmt.Sprintf("%s matches %s.", mod.Tag, mod.TagSHA))

		return
	}
	c.Println(fmt.Sprintf("%s points at %s. Forge will not move it.", mod.Tag, peeled))
}

func reportRemoteTag(c *nabat.Context, repo gitView, cp Checkpoint, mod PlanModule) {
	_, commit, err := repo.RemotePeeled(c.Context(), cp.Plan.Remote, mod.Tag)
	if err != nil {
		c.Println(fmt.Sprintf("Could not read %s from %s. The push result is uncertain. Forge will not push again.", mod.Tag, cp.Plan.Remote))

		return
	}
	switch {
	case commit == "":
		if mod.Step == StepTagged {
			c.Println(fmt.Sprintf("%s is not on %s. The push may not have finished. Forge will not push again.", mod.Tag, cp.Plan.Remote))

			return
		}
		c.Println(fmt.Sprintf("%s was confirmed as pushed, but it is not on %s. Forge will not push again.", mod.Tag, cp.Plan.Remote))
	case commit != mod.TagSHA:
		c.Println(fmt.Sprintf("%s on %s peels to %s. Forge will not move it.", mod.Tag, cp.Plan.Remote, commit))
	case mod.Step == StepTagged:
		c.Println(fmt.Sprintf("%s is on %s and peels to %s. The push may have succeeded. Forge will not push again.", mod.Tag, cp.Plan.Remote, commit))
	default:
		c.Println(fmt.Sprintf("%s is on %s and peels to %s.", mod.Tag, cp.Plan.Remote, commit))
	}
}

// lookupDraft reads a GitHub release without creating one. Tests replace it.
var lookupDraft = func(ctx context.Context, tag string) string {
	token, err := github.Token()
	if err != nil {
		return "GitHub draft status was not checked. No token was available."
	}
	client, err := github.New(token)
	if err != nil {
		return "GitHub draft status was not checked."
	}
	url, draft, ok, err := client.Lookup(ctx, tag)
	if err != nil {
		return fmt.Sprintf("GitHub draft status for %s could not be read.", tag)
	}
	if !ok {
		return fmt.Sprintf("No GitHub release was found for %s.", tag)
	}
	if draft {
		return fmt.Sprintf("GitHub draft exists at %s. Forge will not create another.", url)
	}

	return fmt.Sprintf("GitHub release %s is already published. Forge will not change it.", url)
}

func reportDraft(ctx context.Context, cp Checkpoint) string {
	if cp.ProjectStep == "drafted" && cp.DraftURL != "" {
		return fmt.Sprintf("GitHub draft is recorded at %s.", cp.DraftURL)
	}

	return lookupDraft(ctx, cp.Plan.ProjectTag)
}

func closeFile(f *os.File, err error) error {
	closeErr := f.Close()
	if err == nil {
		return closeErr
	}
	if closeErr != nil {
		return fmt.Errorf("%w (%w)", err, closeErr)
	}

	return err
}

// ErrExclusive is returned when the checkpoint already exists.
var ErrExclusive = errors.New("release checkpoint already exists")
