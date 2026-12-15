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

package commit

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"nabat.dev/nabat"

	"rivaas.dev/tools/forge/internal/ai"
	"rivaas.dev/tools/forge/internal/discover"
	"rivaas.dev/tools/forge/internal/git"
)

// ExitError is a failed forge commit and the status to exit with.
// 1 means cancel or several modules on one branch, 2 means no terminal,
// and 4 means git commit failed.
type ExitError struct {
	Code int
	Err  error
}

// Error returns the message Nabat prints.
func (e *ExitError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}

	return e.Err.Error()
}

// Unwrap returns the cause.
func (e *ExitError) Unwrap() error { return e.Err }

// NeedsTerminal is the error for forge commit outside a terminal.
func NeedsTerminal() error {
	return &ExitError{Code: 2, Err: errNeedsTerminal}
}

// NotReady means the repository cannot take a normal commit.
// Git's own message, when there is one, follows on the next line.
func NotReady(err error) error {
	cause := errRepoNotReady
	if err != nil && err.Error() != git.ErrNotReady.Error() {
		cause = fmt.Errorf("%w\n%s", errRepoNotReady, err.Error())
	}

	return &ExitError{Code: 3, Err: cause}
}

// Generator drafts a commit message. Tests replace it.
type Generator func(ctx context.Context, prompt string) (Message, error)

// UI picks modules, edits the message, and confirms the commit.
// The zero value uses Nabat. A selection error cancels.
// An editor error is returned. A second invalid edit skips the module.
type UI struct {
	Select  func(c *nabat.Context, names []string) ([]string, error)
	Edit    func(c *nabat.Context, prompt, seed string) (string, error)
	Confirm func(c *nabat.Context, prompt string) (bool, error)
}

// Run commits each selected module after the message is edited and confirmed.
// A nil gen uses [Generate]. A zero UI uses Nabat.
func Run(c *nabat.Context, cfg ai.Config, repo *git.Repository, gen Generator, ui UI) error {
	if gen == nil {
		gen = func(ctx context.Context, prompt string) (Message, error) {
			return Generate(ctx, cfg, prompt)
		}
	}
	ui = fillUI(ui)
	modules, selected, err := prepareSelection(c, ui, repo)
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return nil
	}

	created := 0
	for i, sum := range selected {
		ok, commitErr := commitOne(moduleCommit{
			c: c, repo: repo, gen: gen, ui: ui,
			modules: modules, sum: sum, index: i + 1, total: len(selected),
		})
		if commitErr != nil {
			return commitErr
		}
		if ok {
			created++
		}
	}
	c.Info("Created", "commits", created)

	return nil
}

func prepareSelection(c *nabat.Context, ui UI, repo *git.Repository) ([]string, []discover.Summary, error) {
	ctx := c.Context()
	if err := repo.Preflight(ctx); err != nil {
		return nil, nil, NotReady(err)
	}
	deleted, err := repo.Deleted(ctx)
	if err != nil {
		return nil, nil, NotReady(err)
	}
	modules, err := discover.Publishable(repo.Root(), deleted)
	if err != nil {
		return nil, nil, err
	}
	changes, err := repo.Status(ctx)
	if err != nil {
		return nil, nil, NotReady(err)
	}
	summaries := discover.Summaries(changes, modules)
	branch, err := repo.Branch(ctx)
	if err != nil {
		return nil, nil, NotReady(err)
	}
	statePath, err := repo.StateFile(ctx)
	if err != nil {
		return nil, nil, NotReady(err)
	}
	prepared, refuse, active, err := discover.ReadPrepared(statePath, branch)
	if err != nil {
		return nil, nil, err
	}
	if active && refuse != nil {
		return nil, nil, &ExitError{Code: 1, Err: refuse}
	}
	if active {
		sum, ok := findSummary(summaries, prepared)
		if !ok {
			c.Info(fmt.Sprintf("Nothing to commit in %s on %s.", prepared, branch))
			return modules, nil, nil
		}

		return modules, []discover.Summary{sum}, nil
	}
	selected, err := chooseModules(c, ui, summaries)
	if err != nil {
		return nil, nil, err
	}

	return modules, selected, nil
}

type moduleCommit struct {
	c       *nabat.Context
	repo    *git.Repository
	gen     Generator
	ui      UI
	modules []string
	sum     discover.Summary
	index   int
	total   int
}

func commitOne(job moduleCommit) (bool, error) {
	c := job.c
	sum := job.sum
	c.Println(fmt.Sprintf("[%d/%d] %s", job.index, job.total, sum.Name))
	labels, files := listChanges(sum.Changes)
	if len(files) == 0 {
		c.Info("No files to commit", "module", sum.Name)
		return false, nil
	}
	c.List(labels)
	ctx := c.Context()
	diff, err := DiffText(ctx, job.repo, sum.Changes)
	if err != nil {
		return false, err
	}
	prompt, err := Prompt(sum.Name, files, diff)
	if err != nil {
		return false, err
	}
	text, ok, err := Accept(c, job.ui, sum.Name, prompt, job.gen, len(files))
	if err != nil {
		return false, err
	}
	if err = c.Context().Err(); err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}
	add, commitPaths := git.CommitPaths(sum.Changes, func(old string) bool {
		return discover.Category(old, job.modules) == sum.Name
	})
	if _, err = job.repo.CommitFiles(ctx, text, add, commitPaths); err != nil {
		return false, &ExitError{Code: 4, Err: err}
	}
	c.Success("Committed", "module", sum.Name)

	return true, nil
}

func listChanges(changes []git.Change) (labels, files []string) {
	labels = make([]string, 0, len(changes))
	files = make([]string, 0, len(changes))
	for _, ch := range changes {
		if ch.Kind == "skip" || ch.Kind == "unmerged" {
			continue
		}
		files = append(files, ch.Path)
		if ch.OldPath != "" {
			labels = append(labels, ch.OldPath+" -> "+ch.Path)
			continue
		}
		labels = append(labels, ch.Path)
	}

	return labels, files
}

// Accept drafts one commit message, then lets the user edit and confirm it.
// False means skipped or declined. An error is neither.
func Accept(c *nabat.Context, ui UI, scope, prompt string, gen Generator, files int) (string, bool, error) {
	ui = fillUI(ui)
	seed := scope + ": "
	var msg Message
	var draftErr error
	displayErr := c.Spinner(func(ctx context.Context, _ *nabat.Spinner) error {
		msg, draftErr = gen(ctx, prompt)
		return draftErr
	}, nabat.WithTitle("Drafting commit message"),
		nabat.WithSuccessMessage("Drafted commit message"))
	if err := c.Context().Err(); err != nil {
		if displayErr != nil && errors.Is(displayErr, err) {
			return "", false, displayErr
		}
		return "", false, err
	}
	if displayErr != nil && (draftErr == nil || !errors.Is(displayErr, draftErr)) {
		return "", false, displayErr
	}
	if draftErr != nil {
		c.Error("Could not write a commit message.")
		c.Error(draftErr.Error())
	} else if err := ValidateDraft(msg, files); err != nil {
		c.Error("invalid commit message", "reason", err.Error())
	} else {
		seed = Render(scope, msg)
	}
	if err := c.Context().Err(); err != nil {
		return "", false, err
	}
	text, ok, err := editMessage(c, ui, scope, seed, files)
	if err != nil {
		return "", false, err
	}
	if err = c.Context().Err(); err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, nil
	}
	accept, err := ui.Confirm(c, "Commit?")
	if err != nil {
		return "", false, err
	}
	if err = c.Context().Err(); err != nil {
		return "", false, err
	}
	if !accept {
		return "", false, nil
	}
	return text, true, nil
}

// editMessage asks for the message and allows one correction.
// A second invalid edit skips the module unless the command was canceled.
func editMessage(c *nabat.Context, ui UI, scope, seed string, files int) (string, bool, error) {
	text, err := ui.Edit(c, "Edit commit message", seed)
	if err != nil {
		return "", false, err
	}
	if err = ValidateEdited(scope, text, files); err != nil {
		c.Error("invalid commit message", "reason", err.Error())
		if err = c.Context().Err(); err != nil {
			return "", false, err
		}
		text, err = ui.Edit(c, "Edit commit message", text)
		if err != nil {
			return "", false, err
		}
		if err = ValidateEdited(scope, text, files); err != nil {
			c.Error("skipping module", "module", scope, "reason", err.Error())
			if err = c.Context().Err(); err != nil {
				return "", false, err
			}
			return "", false, nil
		}
	}
	return strings.TrimSpace(text), true, nil
}

func chooseModules(c *nabat.Context, ui UI, summaries []discover.Summary) ([]discover.Summary, error) {
	if len(summaries) == 0 {
		c.Info("Nothing to commit")
		return nil, nil
	}
	rows := make([][]string, 0, len(summaries))
	names := make([]string, 0, len(summaries))
	for _, sum := range summaries {
		names = append(names, sum.Name)
		rows = append(rows, []string{
			sum.Name,
			strconv.Itoa(sum.Staged),
			strconv.Itoa(sum.Modified),
			strconv.Itoa(sum.Untracked),
		})
	}
	c.Table([]string{"Module", "Staged", "Modified", "Untracked"}, rows)
	chosen, err := ui.Select(c, names)
	if err != nil {
		return nil, err
	}
	if len(chosen) == 0 {
		c.Info("Nothing to commit")
		return nil, nil
	}
	selected := make([]discover.Summary, 0, len(chosen))
	for _, name := range chosen {
		sum, ok := findSummary(summaries, name)
		if ok {
			selected = append(selected, sum)
		}
	}

	return selected, nil
}

func fillUI(ui UI) UI {
	if ui.Select == nil {
		ui.Select = func(c *nabat.Context, names []string) ([]string, error) {
			// Height is the field body (title + options). Help is rendered
			// outside it, so do not pad for chrome or the list grows empty
			// space above the hint.
			return c.MultiSelect(
				"Select modules to commit",
				names,
				nil,
				nabat.WithHeight(len(names)+1),
			)
		}
	}
	if ui.Edit == nil {
		ui.Edit = func(c *nabat.Context, prompt, seed string) (string, error) {
			// WithPrefill seeds the TTY widget. WithDefault alone does not.
			// TextInput + WithEditor is required for multi-line commit bodies;
			// Input ignores WithEditor and stays single-line.
			return c.TextInput(prompt, nabat.WithEditor(), nabat.WithPrefill(seed))
		}
	}
	if ui.Confirm == nil {
		ui.Confirm = func(c *nabat.Context, prompt string) (bool, error) {
			return c.Confirm(prompt)
		}
	}

	return ui
}

func findSummary(all []discover.Summary, name string) (discover.Summary, bool) {
	for _, sum := range all {
		if sum.Name == name {
			return sum, true
		}
	}

	return discover.Summary{}, false
}
