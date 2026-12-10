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

// Package discover groups work tree paths into publishable modules and contrib.
package discover

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"rivaas.dev/tools/forge/internal/git"
)

// branchRefuseError matches scripts/contrib/lib.sh wording for a prepared
// branch that cannot produce one commit.
type branchRefuseError struct {
	branch string
	plans  bool
}

func (e *branchRefuseError) Error() string {
	if e.plans {
		return fmt.Sprintf("Branch %s is recorded under more than one plan. No commit was created.", e.branch)
	}

	return fmt.Sprintf("Branch %s does not map to one module. No commit was created.", e.branch)
}

// Publishable returns module directories under root.
// A deleted go.mod still counts. Examples, benchmarks, integration trees,
// tools/, and the repository root do not. deleted holds paths relative to root.
func Publishable(root string, deleted []string) ([]string, error) {
	seen := map[string]struct{}{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}

			return nil
		}
		if d.Name() != "go.mod" {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		addModule(seen, rel)

		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, path := range deleted {
		slash := filepath.ToSlash(path)
		if slash != "go.mod" && !strings.HasSuffix(slash, "/go.mod") {
			continue
		}
		addModule(seen, filepath.ToSlash(filepath.Dir(slash)))
	}
	out := make([]string, 0, len(seen))
	for dir := range seen {
		out = append(out, dir)
	}
	slices.Sort(out)

	return out, nil
}

func addModule(seen map[string]struct{}, dir string) {
	dir = filepath.ToSlash(dir)
	if dir == "." || dir == "" || auxiliary(dir) || underTools(dir) {
		return
	}
	seen[dir] = struct{}{}
}

// Category returns the module that owns path, or "contrib".
// modules are the directories from [Publishable]. An example or benchmark
// belongs to its parent.
func Category(path string, modules []string) string {
	set := make(map[string]struct{}, len(modules))
	for _, mod := range modules {
		set[filepath.ToSlash(mod)] = struct{}{}
	}
	dir := filepath.ToSlash(filepath.Dir(path))
	for dir != "." && dir != "" && dir != "/" {
		if !auxiliary(dir) {
			if _, ok := set[dir]; ok {
				return dir
			}
		}
		next := filepath.ToSlash(filepath.Dir(dir))
		if next == dir {
			break
		}
		dir = next
	}

	return "contrib"
}

func auxiliary(dir string) bool {
	s := "/" + filepath.ToSlash(dir) + "/"
	return strings.Contains(s, "/examples/") ||
		strings.Contains(s, "/example/") ||
		strings.Contains(s, "/benchmarks/") ||
		strings.Contains(s, "/integration/")
}

func underTools(dir string) bool {
	s := filepath.ToSlash(dir)
	return s == "tools" || strings.HasPrefix(s, "tools/")
}

// Summary is one module that has uncommitted changes.
type Summary struct {
	Name      string
	Staged    int
	Modified  int
	Untracked int
	Changes   []git.Change
}

// Summaries groups changes by [Category]. contrib comes last.
func Summaries(changes []git.Change, modules []string) []Summary {
	byName := map[string]*Summary{}
	var names []string
	for _, ch := range changes {
		if ch.Path == "" || ch.Kind == "skip" {
			continue
		}
		name := Category(ch.Path, modules)
		sum := byName[name]
		if sum == nil {
			sum = &Summary{Name: name}
			byName[name] = sum
			names = append(names, name)
		}
		sum.Changes = append(sum.Changes, ch)
		staged, modified, untracked := counts(ch)
		sum.Staged += staged
		sum.Modified += modified
		sum.Untracked += untracked
	}
	slices.Sort(names)
	var mods, rest []Summary
	for _, name := range names {
		sum := *byName[name]
		if name == "contrib" {
			rest = append(rest, sum)
			continue
		}
		mods = append(mods, sum)
	}

	return append(mods, rest...)
}

func counts(ch git.Change) (staged, modified, untracked int) {
	kind := ch.Kind
	if kind == "deleted" {
		if strings.HasPrefix(ch.XY, " ") {
			kind = "unstaged"
		} else {
			kind = "staged"
		}
	}
	switch kind {
	case "staged", "renamed":
		return 1, 0, 0
	case "unstaged":
		return 0, 1, 0
	case "untracked":
		return 0, 0, 1
	case "both":
		return 1, 1, 0
	default:
		return 0, 0, 0
	}
}

// Prepared reports the module recorded for branch.
// active is false when the branch is not recorded. refuse is set when it
// maps to more than one module or plan.
func Prepared(data []byte, branch string) (module string, refuse error, active bool) {
	if len(bytesTrim(data)) == 0 || branch == "" || branch == "HEAD" {
		return "", nil, false
	}
	var state prState
	if err := json.Unmarshal(data, &state); err != nil {
		return "", nil, false
	}
	var plans []prPlan
	for _, issue := range state.Issues {
		for _, plan := range issue.Plans {
			if plan.Branch == branch {
				plans = append(plans, plan)
			}
		}
	}
	if len(plans) == 0 {
		return "", nil, false
	}
	seenMod := map[string]struct{}{}
	var mods []string
	for _, plan := range plans {
		if len(plan.Modules) != 1 {
			continue
		}
		name := plan.Modules[0]
		if _, ok := seenMod[name]; ok {
			continue
		}
		seenMod[name] = struct{}{}
		mods = append(mods, name)
	}
	if len(mods) != 1 {
		return "", &branchRefuseError{branch: branch}, true
	}
	seenID := map[string]struct{}{}
	for _, plan := range plans {
		seenID[plan.ID] = struct{}{}
	}
	if len(seenID) != 1 {
		return "", &branchRefuseError{branch: branch, plans: true}, true
	}

	return mods[0], nil, true
}

func bytesTrim(data []byte) []byte {
	return []byte(strings.TrimSpace(string(data)))
}

type prState struct {
	Issues map[string]struct {
		Plans []prPlan `json:"plans"`
	} `json:"issues"`
}

type prPlan struct {
	ID      string   `json:"id"`
	Branch  string   `json:"branch"`
	Modules []string `json:"modules"`
}

// ReadPrepared loads the state file. A missing file is not a prepared branch.
func ReadPrepared(path, branch string) (module string, refuse error, active bool, err error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: path is the git common-dir state file
	if os.IsNotExist(err) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	module, refuse, active = Prepared(data, branch)

	return module, refuse, active, nil
}
