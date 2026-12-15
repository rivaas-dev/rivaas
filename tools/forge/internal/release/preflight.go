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
	"regexp"

	"rivaas.dev/tools/forge/internal/git"
)

var (
	scpRemote = regexp.MustCompile(`^git@github\.com:rivaas-dev/rivaas(?:\.git)?$`)
	sshRemote = regexp.MustCompile(`^ssh://git@github\.com/rivaas-dev/rivaas(?:\.git)?$`)
)

// Preflight rejects a dirty tree and a repository that cannot take a commit.
// It does not fetch.
func Preflight(ctx context.Context, repo *git.Repository) error {
	if err := repo.Preflight(ctx); err != nil {
		return stop("%w", err)
	}
	changes, err := repo.Status(ctx)
	if err != nil {
		return stop("%w", err)
	}
	if len(changes) > 0 {
		return stop("%s", "the work tree has uncommitted changes. nothing was fetched.")
	}

	return nil
}

// PublishRemote returns the remote that publishes rivaas-dev/rivaas.
// upstream wins when both origin and upstream match. https is rejected.
func PublishRemote(ctx context.Context, repo *git.Repository) (string, error) {
	names, err := repo.RemoteNames(ctx)
	if err != nil {
		return "", stop("%w", err)
	}
	var matched []string
	for _, name := range names {
		ok, checkErr := remotePublishes(ctx, repo, name)
		if checkErr != nil {
			return "", checkErr
		}
		if ok {
			matched = append(matched, name)
		}
	}
	return chooseRemote(matched)
}

// ConfirmRemote checks the approved remote again after review.
// The selected fetch URL and every push URL must be the rivaas SSH remote.
func ConfirmRemote(ctx context.Context, repo *git.Repository, name string) error {
	ok, err := remotePublishes(ctx, repo, name)
	if err != nil {
		return err
	}
	if !ok {
		return stop("remote %s is not an ssh remote for rivaas-dev/rivaas", name)
	}
	return nil
}

func remotePublishes(ctx context.Context, repo *git.Repository, name string) (bool, error) {
	fetch, err := repo.RemoteURLs(ctx, name, false)
	if err != nil {
		return false, stop("%w", err)
	}
	push, err := repo.RemoteURLs(ctx, name, true)
	if err != nil {
		return false, stop("%w", err)
	}
	if len(fetch) == 0 || !publishSSH(fetch[0]) || len(push) == 0 {
		return false, nil
	}
	for _, url := range push {
		if !publishSSH(url) {
			return false, nil
		}
	}
	return true, nil
}

func publishSSH(url string) bool {
	return scpRemote.MatchString(url) || sshRemote.MatchString(url)
}

func chooseRemote(names []string) (string, error) {
	found := map[string]struct{}{}
	for _, name := range names {
		found[name] = struct{}{}
	}
	if _, ok := found["upstream"]; ok {
		return "upstream", nil
	}
	if _, ok := found["origin"]; ok {
		return "origin", nil
	}
	for name := range found {
		return name, nil
	}
	return "", stop("%s", "no ssh remote for rivaas-dev/rivaas")
}

// Fetch loads tags and refuses a fetch that moves HEAD.
func Fetch(ctx context.Context, repo *git.Repository, remote string) error {
	if err := repo.FetchTags(ctx, remote); err != nil {
		return stop("%w", err)
	}

	return nil
}

// Synced requires HEAD to equal the remote branch.
func Synced(ctx context.Context, repo *git.Repository, remote, branch string) error {
	head, err := repo.Head(ctx)
	if err != nil {
		return stop("%w", err)
	}
	remoteSHA, err := repo.RemoteBranch(ctx, remote, branch)
	if err != nil {
		return stop("%w", err)
	}
	if remoteSHA == "" || remoteSHA != head {
		return stop("head is not %s/%s. nothing was tagged.", remote, branch)
	}

	return nil
}

// ProjectTag is release-YYYY.M.D, or the next free .N suffix.
func ProjectTag(year, month, day int, exists func(string) (bool, error)) (string, error) {
	base := fmt.Sprintf("release-%d.%d.%d", year, month, day)
	taken, err := exists(base)
	if err != nil {
		return "", err
	}
	if !taken {
		return base, nil
	}
	for n := 1; n < 100; n++ {
		name := fmt.Sprintf("%s.%d", base, n)
		taken, err = exists(name)
		if err != nil {
			return "", err
		}
		if !taken {
			return name, nil
		}
	}

	return "", stop("%s", "no free project tag")
}
