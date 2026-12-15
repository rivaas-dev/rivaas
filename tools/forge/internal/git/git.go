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

// Package git runs the git executable. Git config, signing, hooks, and the
// index stay with git. This package does not prompt and does not call Cursor.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	// ErrNotReady means the repository cannot take an ordinary commit.
	ErrNotReady   = errors.New("the repository is not ready for a normal commit")
	errCommitArgs = errors.New("commit needs a message and at least one path")
)

// Change is one porcelain status row.
type Change struct {
	XY      string
	Path    string
	OldPath string
	Kind    string
}

// Repository runs git in one work tree.
type Repository struct {
	bin  string
	root string
}

// Root returns the work tree root.
func (r *Repository) Root() string {
	if r == nil {
		return ""
	}

	return r.root
}

// Open returns the repository that contains dir.
// An empty dir uses the current directory.
func Open(ctx context.Context, dir string) (*Repository, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("git: %w", err)
	}
	if dir == "" {
		dir, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}
	//nolint:gosec // G204: bin is LookPath("git")
	cmd := exec.CommandContext(ctx, bin, "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	cmd.Env = os.Environ()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git rev-parse: %w", err)
	}

	return &Repository{bin: bin, root: strings.TrimSpace(string(out))}, nil
}

func (r *Repository) run(ctx context.Context, stdin io.Reader, args ...string) ([]byte, error) {
	stdout, stderr, err := r.exec(ctx, stdin, args...)
	if err != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}

		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, msg)
	}

	return stdout, nil
}

func (r *Repository) exec(ctx context.Context, stdin io.Reader, args ...string) ([]byte, []byte, error) {
	//nolint:gosec // G204: r.bin is LookPath("git"); args are built by this package
	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Dir = r.root
	cmd.Env = os.Environ()
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = fmt.Errorf("%w: %w", ctx.Err(), err)
	}

	return stdout.Bytes(), stderr.Bytes(), err
}

// Status reads porcelain v1, including individual untracked files.
func (r *Repository) Status(ctx context.Context) ([]Change, error) {
	out, err := r.run(ctx, nil, "status", "--porcelain=v1", "-z", "-uall")
	if err != nil {
		return nil, err
	}

	return parseStatus(r.root, out), nil
}

// DiffHEAD returns the work tree diff of tracked paths against HEAD.
func (r *Repository) DiffHEAD(ctx context.Context, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	args := append([]string{"--literal-pathspecs", "diff", "HEAD", "--"}, paths...)
	out, err := r.run(ctx, nil, args...)
	if err != nil {
		return "", err
	}

	return string(out), nil
}

// DiffUntracked returns the diff of an untracked file.
// Exit code 1 from git is a normal diff. A higher code is an error.
func (r *Repository) DiffUntracked(ctx context.Context, path string) (string, error) {
	args := []string{"--literal-pathspecs", "diff", "--no-index", "--", "/dev/null", path}
	stdout, stderr, err := r.exec(ctx, nil, args...)
	if err == nil {
		return string(stdout), nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return string(stdout), nil
	}
	msg := strings.TrimSpace(string(stderr))
	if msg == "" {
		return "", fmt.Errorf("git diff: %w", err)
	}

	return "", fmt.Errorf("git diff: %w: %s", err, msg)
}

// Blob reads a file from a commit. It is not used to classify untracked paths.
func (r *Repository) Blob(ctx context.Context, rev, path string) ([]byte, error) {
	if rev == "" || path == "" {
		return nil, fmt.Errorf("git show needs a revision and a path")
	}
	out, err := r.run(ctx, nil, "show", rev+":"+path)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Deleted lists paths removed in the work tree or already staged for deletion.
// git ls-files -d covers unstaged work-tree removals. Staged removals from
// git rm need diff --cached --diff-filter=D.
func (r *Repository) Deleted(ctx context.Context) ([]string, error) {
	unstaged, err := r.run(ctx, nil, "ls-files", "-d", "-z")
	if err != nil {
		return nil, err
	}
	staged, err := r.run(ctx, nil, "diff", "--cached", "--name-only", "-z", "--diff-filter=D")
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{})
	var out []string
	for _, path := range append(splitNUL(unstaged), splitNUL(staged)...) {
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		out = append(out, path)
	}

	return out, nil
}

// StateFile is the pull-request state file for this checkout.
func (r *Repository) StateFile(ctx context.Context) (string, error) {
	common, err := r.commonDir(ctx)
	if err != nil {
		return "", err
	}

	return filepath.Join(common, "rivaas", "pr-state.json"), nil
}

// ReleaseState is the release checkpoint for this checkout.
func (r *Repository) ReleaseState(ctx context.Context) (string, error) {
	common, err := r.commonDir(ctx)
	if err != nil {
		return "", err
	}

	return filepath.Join(common, "rivaas", "forge-release.json"), nil
}

func (r *Repository) commonDir(ctx context.Context) (string, error) {
	out, err := r.run(ctx, nil, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	common := strings.TrimSpace(string(out))
	if !filepath.IsAbs(common) {
		common = filepath.Join(r.root, common)
	}

	return common, nil
}

// Head returns the current commit.
func (r *Repository) Head(ctx context.Context) (string, error) {
	out, err := r.run(ctx, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// FetchTags fetches tags and refuses a fetch that moves HEAD.
func (r *Repository) FetchTags(ctx context.Context, remote string) error {
	before, err := r.Head(ctx)
	if err != nil {
		return err
	}
	if _, err = r.run(ctx, nil, "fetch", remote, "--tags"); err != nil {
		return err
	}
	after, err := r.Head(ctx)
	if err != nil {
		return err
	}
	if before != after {
		return fmt.Errorf("fetch moved HEAD from %s to %s", before, after)
	}

	return nil
}

// TagExists reports whether refs/tags/name is present locally.
func (r *Repository) TagExists(ctx context.Context, name string) (bool, error) {
	_, _, err := r.exec(ctx, nil, "show-ref", "--verify", "--quiet", "refs/tags/"+name)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}

	return false, err
}

// AnnotatedTag creates an annotated tag at sha. An existing tag is an error.
func (r *Repository) AnnotatedTag(ctx context.Context, name, sha, message string) error {
	exists, err := r.TagExists(ctx, name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("tag %s already exists", name)
	}
	_, err = r.run(ctx, strings.NewReader(message), "tag", "-a", name, "-F", "-", sha)

	return err
}

// PushAtomic pushes refspecs in one atomic push.
// --no-follow-tags keeps push.followTags from adding other reachable tags.
func (r *Repository) PushAtomic(ctx context.Context, remote string, refspecs []string) error {
	args := append([]string{"push", "--atomic", "--no-follow-tags", remote}, refspecs...)
	_, err := r.run(ctx, nil, args...)

	return err
}

// Peel returns the commit an annotated tag points at.
func (r *Repository) Peel(ctx context.Context, tag string) (string, error) {
	out, err := r.run(ctx, nil, "rev-parse", "--verify", tag+"^{commit}")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// RemoteBranch returns the SHA of refs/heads/branch on remote.
func (r *Repository) RemoteBranch(ctx context.Context, remote, branch string) (string, error) {
	return r.remoteSHA(ctx, remote, "refs/heads/"+branch, "refs/heads/"+branch)
}

// RemotePeeled returns the tag object SHA and the peeled commit SHA.
// An absent tag returns empty strings and a nil error.
func (r *Repository) RemotePeeled(ctx context.Context, remote, tag string) (string, string, error) {
	ref := "refs/tags/" + tag
	out, err := r.run(ctx, nil, "ls-remote", remote, ref, ref+"^{}")
	if err != nil {
		return "", "", err
	}
	var tagObject, commit string
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		switch fields[1] {
		case ref:
			tagObject = fields[0]
		case ref + "^{}":
			commit = fields[0]
		}
	}

	return tagObject, commit, nil
}

// RemoteNames lists remote names.
func (r *Repository) RemoteNames(ctx context.Context) ([]string, error) {
	out, err := r.run(ctx, nil, "remote")
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// RemoteURLs lists fetch URLs, or push URLs when push is set.
// The first fetch URL is the selected fetch target.
func (r *Repository) RemoteURLs(ctx context.Context, name string, push bool) ([]string, error) {
	args := []string{"remote", "get-url"}
	if push {
		args = append(args, "--push")
	}
	args = append(args, "--all", name)
	out, err := r.run(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// CommitParents returns the parent SHAs of rev. The commit itself is omitted.
func (r *Repository) CommitParents(ctx context.Context, rev string) ([]string, error) {
	out, err := r.run(ctx, nil, "rev-list", "--parents", "-n", "1", rev)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) == 0 {
		return nil, fmt.Errorf("git rev-list returned no commit")
	}
	return fields[1:], nil
}

// DiffTreePaths lists paths changed between parent and sha.
// Rename detection is off, and names are separated by NUL.
func (r *Repository) DiffTreePaths(ctx context.Context, parent, sha string) ([]string, error) {
	out, err := r.run(ctx, nil, "diff-tree", "--no-commit-id", "--name-only", "--no-renames", "-r", "-z", parent, sha)
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, nil
	}
	parts := bytes.Split(out, []byte{0})
	paths := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		paths = append(paths, string(part))
	}
	return paths, nil
}

// Remotes returns `git remote -v`.
func (r *Repository) Remotes(ctx context.Context) (string, error) {
	out, err := r.run(ctx, nil, "remote", "-v")
	if err != nil {
		return "", err
	}

	return string(out), nil
}

// Tags lists local tag names.
func (r *Repository) Tags(ctx context.Context) ([]string, error) {
	out, err := r.run(ctx, nil, "tag", "--list")
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}

	return strings.Split(text, "\n"), nil
}

// emptyTree is the Git empty tree. A module with no previous tag is diffed against it.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// DiffRange returns the diff of dir for a revision range such as tag..HEAD.
// An empty spec is the full history of dir, from the empty tree to HEAD.
func (r *Repository) DiffRange(ctx context.Context, spec, dir string) (string, error) {
	args := []string{"diff"}
	if spec == "" {
		args = append(args, emptyTree, "HEAD")
	} else {
		args = append(args, spec)
	}
	args = append(args, "--", dir)
	out, err := r.run(ctx, nil, args...)
	if err != nil {
		return "", err
	}

	return string(out), nil
}

// Subjects returns commit subjects, oldest first.
// spec is a revision range such as tag..HEAD. An empty spec is every commit
// that touches dir. limit 0 means no limit.
func (r *Repository) Subjects(ctx context.Context, spec, dir string, limit int) ([]string, error) {
	return r.logFormat(ctx, "%s", spec, dir, limit)
}

// Messages returns full commit messages, oldest first, one string per commit.
// A message is the subject plus any body. spec and limit match Subjects.
func (r *Repository) Messages(ctx context.Context, spec, dir string, limit int) ([]string, error) {
	args := []string{"log", "-z", "--format=%B", "--reverse"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	if spec == "" {
		args = append(args, "HEAD")
	} else {
		args = append(args, spec)
	}
	args = append(args, "--", dir)
	out, err := r.run(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	text := strings.TrimRight(string(out), "\x00")
	if text == "" {
		return nil, nil
	}
	parts := strings.Split(text, "\x00")
	messages := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimRight(part, "\n")
		if part == "" {
			continue
		}
		messages = append(messages, part)
	}

	return messages, nil
}

// CommitIDs returns commit SHAs, oldest first, for the same range as Subjects.
// limit 0 means no limit.
func (r *Repository) CommitIDs(ctx context.Context, spec, dir string, limit int) ([]string, error) {
	return r.logFormat(ctx, "%H", spec, dir, limit)
}

func (r *Repository) logFormat(ctx context.Context, format, spec, dir string, limit int) ([]string, error) {
	args := []string{"log", "--format=" + format, "--reverse"}
	if limit > 0 {
		args = append(args, "-n", strconv.Itoa(limit))
	}
	if spec == "" {
		args = append(args, "HEAD")
	} else {
		args = append(args, spec)
	}
	args = append(args, "--", dir)
	out, err := r.run(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}

	return strings.Split(text, "\n"), nil
}

func (r *Repository) remoteSHA(ctx context.Context, remote, ref, want string) (string, error) {
	out, err := r.run(ctx, nil, "ls-remote", remote, ref)
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == want {
			return fields[0], nil
		}
	}

	return "", nil
}

// Branch returns the current branch name.
func (r *Repository) Branch(ctx context.Context) (string, error) {
	out, err := r.run(ctx, nil, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// Preflight reports whether a normal commit can be created.
// A dirty tree is fine. It returns [ErrNotReady] when Git is busy with
// another operation, or HEAD is detached.
func (r *Repository) Preflight(ctx context.Context) error {
	work, err := r.run(ctx, nil, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(work)) != "true" {
		return ready(err)
	}
	bare, err := r.run(ctx, nil, "rev-parse", "--is-bare-repository")
	if err != nil || strings.TrimSpace(string(bare)) != "false" {
		return ready(err)
	}
	if _, err = r.run(ctx, nil, "symbolic-ref", "--quiet", "HEAD"); err != nil {
		return ready(err)
	}
	for _, name := range []string{
		"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply",
	} {
		var out []byte
		out, err = r.run(ctx, nil, "rev-parse", "--git-path", name)
		if err != nil {
			return ready(err)
		}
		path := strings.TrimSpace(string(out))
		if !filepath.IsAbs(path) {
			path = filepath.Join(r.root, path)
		}
		if _, statErr := os.Stat(path); statErr == nil {
			return ready(nil)
		}
	}
	changes, err := r.Status(ctx)
	if err != nil {
		return ready(err)
	}
	for _, ch := range changes {
		if ch.Kind == "unmerged" {
			return ready(nil)
		}
	}

	return nil
}

func ready(err error) error {
	if err == nil {
		return ErrNotReady
	}

	return fmt.Errorf("%w: %w", ErrNotReady, err)
}

// CommitFiles commits message and returns the new HEAD hash.
// add is passed to git add. commit is passed to git commit --only.
// A rename's old path and a staged deletion belong only in commit.
func (r *Repository) CommitFiles(ctx context.Context, message string, add, commit []string) (string, error) {
	if strings.TrimSpace(message) == "" || len(commit) == 0 {
		return "", errCommitArgs
	}
	if len(add) > 0 {
		args := append([]string{"--literal-pathspecs", "add", "-A", "--"}, add...)
		if _, err := r.run(ctx, nil, args...); err != nil {
			return "", err
		}
	}
	args := append([]string{"--literal-pathspecs", "commit", "--only", "-F", "-", "--"}, commit...)
	if _, err := r.run(ctx, strings.NewReader(message), args...); err != nil {
		return "", err
	}
	out, err := r.run(ctx, nil, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// CommitPaths builds the add and commit path lists.
// A staged deletion and a rename's old path are committed, not added.
// sameOld reports whether that old path belongs to this module.
func CommitPaths(changes []Change, sameOld func(old string) bool) (add, commit []string) {
	for _, ch := range changes {
		if ch.Path == "" || ch.Kind == "skip" || ch.Kind == "unmerged" {
			continue
		}
		if ch.OldPath != "" && sameOld != nil && sameOld(ch.OldPath) {
			commit = append(commit, ch.OldPath)
		}
		commit = append(commit, ch.Path)
		if !stagedDeletion(ch) {
			add = append(add, ch.Path)
		}
	}

	return add, commit
}

func stagedDeletion(ch Change) bool {
	return ch.XY != "" && ch.XY[0] == 'D'
}

func parseStatus(root string, data []byte) []Change {
	recs := bytes.Split(data, []byte{0})
	if len(recs) > 0 && len(recs[len(recs)-1]) == 0 {
		recs = recs[:len(recs)-1]
	}
	var out []Change
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 4 {
			continue
		}
		xy := string(rec[:2])
		path := string(rec[3:])
		var old string
		if renamed(xy) {
			i++
			if i >= len(recs) {
				break
			}
			// The path that still exists is the destination. Git's -z order varies.
			path, old = renamePaths(root, path, string(recs[i]))
		}
		out = append(out, Change{XY: xy, Path: path, OldPath: old, Kind: kind(xy)})
	}

	return out
}

func renamePaths(root, first, second string) (path, old string) {
	firstExists := pathExists(filepath.Join(root, filepath.FromSlash(first)))
	secondExists := pathExists(filepath.Join(root, filepath.FromSlash(second)))
	if firstExists && !secondExists {
		return first, second
	}
	if secondExists && !firstExists {
		return second, first
	}

	return first, second
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func renamed(xy string) bool {
	if len(xy) < 2 {
		return false
	}

	return xy[0] == 'R' || xy[0] == 'C' || xy[1] == 'R' || xy[1] == 'C'
}

func kind(xy string) string {
	switch xy {
	case "UU", "AA", "DD", "AU", "UA", "DU", "UD":
		return "unmerged"
	case "??":
		return "untracked"
	case "AD", "  ":
		return "skip"
	}
	if renamed(xy) {
		return "renamed"
	}
	if len(xy) == 2 && (xy[0] == 'D' || xy[1] == 'D') {
		return "deleted"
	}
	if len(xy) == 2 && xy[1] == ' ' {
		return "staged"
	}
	if len(xy) == 2 && xy[0] == ' ' {
		return "unstaged"
	}

	return "both"
}

func splitNUL(data []byte) []string {
	recs := bytes.Split(data, []byte{0})
	var out []string
	for _, rec := range recs {
		if len(rec) == 0 {
			continue
		}
		out = append(out, string(rec))
	}

	return out
}
