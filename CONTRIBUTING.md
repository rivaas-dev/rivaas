# Contributing to Rivaas

Rivaas is a multi-module Go repository. Each module has its own `go.mod`, its own version, and its own Git tag. A change in one module should land in its own commit and, by default, its own pull request.

This guide covers the whole path: local work, commits, pull requests, review, and releases. Nix helpers are optional. A pull request opened by hand uses the same template and the same checks.

## Contents

- [Repository layout](#repository-layout)
- [What you need](#what-you-need)
- [Nix workflow](#nix-workflow)
- [Manual workflow](#manual-workflow)
- [Commits](#commits)
- [Pull requests](#pull-requests)
- [Tests and quality checks](#tests-and-quality-checks)
- [Dependencies across modules](#dependencies-across-modules)
- [Releases](#releases)
- [Troubleshooting](#troubleshooting)

## Repository layout

The modules that are published live in their own directories:

| Directory | Module path |
| --- | --- |
| `app/` | `rivaas.dev/app` |
| `router/` | `rivaas.dev/router` |
| `binding/` | `rivaas.dev/binding` |
| `validation/` | `rivaas.dev/validation` |
| `config/` | `rivaas.dev/config` |
| `logging/` | `rivaas.dev/logging` |
| `metrics/` | `rivaas.dev/metrics` |
| `tracing/` | `rivaas.dev/tracing` |
| `openapi/` | `rivaas.dev/openapi` |
| `errors/` | `rivaas.dev/errors` |
| `middleware/<name>/` | `rivaas.dev/middleware/<name>` |

`go.work` ties those modules together on your machine. It is for local development. People who `go get` a released module do not use this workspace.

A released module has its own tag. `middleware/cors` is one of those, even though it sits under `middleware/`. `app/examples/02-blog` and `router/benchmarks` also have a `go.mod`, so they can build on their own, but they are not released separately. Changes there belong to `app` and `router`. Files outside every released module, such as Nix files, workflows, and the root README, use the `contrib` group.

Module boundaries matter because each module is versioned on its own. A commit that mixes `router` and `app` is hard to tag, hard to review, and easy to release in the wrong order.

Two kinds of dependency show up in this repo:

- A **declared dependency** is a `require` line in `go.mod`. `app` requires a released `router` version.
- A **change-level dependency** means the code you are writing needs behavior that is not in a released tag yet.

A declared dependency does not mean your current edit has to wait. A change-level dependency does.

## What you need

Install Go 1.27 or newer for the full workspace. `go.work` and `app/go.mod` require Go 1.27. Most other modules declare Go 1.25, so a change that stays inside one of those modules can be tested with Go 1.25. Use Go 1.27 if you build `app` or use `go.work`.

You also need Git. To open a pull request from the terminal, install the [GitHub CLI](https://cli.github.com/) (`gh`) and run `gh auth login`. The GitHub website works without `gh`.

Nix is the recommended way to get the same tools CI uses. From the repository root:

```bash
nix develop
```

The development shell provides Go 1.27, `golangci-lint`, `git`, `gh`, `gum`, and `jq`. Prepare asks Cursor Agent for each module's short description, and that step stops when Agent is missing or its text cannot be used. The commit helper can also ask Agent for a message, and you can type that message yourself.

These commands are the helpers. They are not required:

```bash
nix run .#commit-check
nix run .#commit
nix run .#pr -- prepare 123
nix run .#pr -- create
nix run .#pr -- status
nix run .#release-check
nix run .#release
```

Pass arguments after `--`. Nix otherwise treats them as its own flags.

## Nix workflow

Start from an existing GitHub issue. The helper does not create that issue.

```bash
nix run .#pr -- prepare 123
```

The command reads the issue, looks at your branch and working tree, and lists modules with uncommitted changes. Pick every module that belongs to this issue. Each selected module becomes its own branch and its own pull request. There is no grouped pull request.

It then asks which of those changes need new code that is not released yet. Answer from the work you actually did. A `require` line in `go.mod` is only a hint.

Cursor Agent then writes a short description for each selected module. It reads that module's uncommitted changes: staged edits, unstaged edits, new files, deletions, and renames. The parent issue is extra context, and the description has to match the diff. You can edit the line before you continue. Prepare uses the line you confirm for the sub-issue title, the branch name, and later the pull request title.

Prepare stops when Agent is unavailable, when Agent fails, or when the description is empty or not valid. No branch, sub-issue, or plan is created in that case. Sign in with `cursor-agent login` when Agent asks, then run prepare again.

For each module that can move now, prepare checks out that module's branch in this same directory. It does not create another checkout. Edits in other modules stay in the working tree, including staged parts of those files. Nothing is committed, pushed, or tagged.

Example: the tree has edits in `binding`, `router`, `app`, and `logging`, and you select `router`. You land on the router branch. The other edits stay uncommitted. The next commit should be the router module only.

If `app` needs the new router behavior, `app` is recorded and left uncommitted until that router change is merged and tagged. Run prepare again for `app` after that. Prepare checks out one ready module at a time.

Next, in this same directory:

```bash
nix run .#commit
```

`nix run .#commit` is the commit tool. On a branch that prepare created, it commits that module and does not offer any other module. On any other branch it still lets you choose. It commits with `git commit --only`, so staged files from another module stay staged and stay out of this commit. Read the message before you accept it. A generated message is a draft. If the diff is long, the draft is based on a partial sample and the tool says so.

Then:

```bash
nix run .#pr -- create
```

Create compares the branch with the default branch, refuses to open a second pull request for the same branch, and fills in the pull request template. It drafts the summary from the branch diff when Cursor Agent is available. You can edit the title and the body before the pull request is opened. If Agent cannot draft the summary, create asks you to write it and does not open an empty description. The title looks like `router: add configurable timeout`. It uses the same prefix as the commit: the module path, or `contrib` for repository-wide files.

A single-module issue does not get a sub-issue. The branch is named `router/123-add-configurable-timeout`. The pull request says `Refs #123` unless you confirm that this pull request finishes the whole issue, in which case it may say `Closes #123`. Create asks GitHub whether the issue already has sub-issues. If it does, or if that lookup fails, the pull request cannot close the parent. If the edited body would still close it, create stops and leaves the pull request unopened.

When the issue needs more than one module, prepare creates one GitHub sub-issue per module before it names the branches. This needs `gh` 2.94.0 or newer, which is what `nix run .#pr` provides. The branch uses the sub-issue number: `binding/6-expose-binding-helpers` and `app/7-add-generic-bind-methods`. Each pull request says `Refs #123` for the parent. It says `Closes #6` only when you confirm that it finishes that sub-issue. It never closes the parent. If a create does not record a number, prepare stops and does not create another issue. If the issue does exist, rerun with `RIVAAS_SUBISSUE_MAP=binding=6`. The mapped issue must belong to this repository and this parent. An issue that already has a different parent is not moved.

Prepare lists existing plans as well as modules with uncommitted changes, so a blocked module can be resumed after its dependency is released. An issue that later needs a second module can attach a sub-issue to the plan that already has a branch. The branch is not renamed, and an open pull request is not edited. Check that the existing pull request does not use `Fixes` or `Closes` on the parent.

A dependency line names one pull request and its scope: `#8 binding/v0.4.0`, `#9 router/v0.5.1`, or `#10 contrib`. Separate several with commas. A line without a pull request number, or a tag that is not a module release, fails the policy check. `contrib` is only valid when that pull request changes repository-wide files. It does not skip a module release. A closed pull request that was not merged does not count. The merge has to be on the remote default branch, and the tag has to be on that remote now. The consumer `go.mod` must require that same version. The policy check reads that requirement from the committed `go.mod` with `go mod edit -json`. An edit that is not committed does not count. It checks that the published tag contains the merge. It does not close the parent issue. A maintainer still decides that the whole feature is done.

An issue that starts with one module and later needs another keeps the existing branch. Prepare explains that, and it does not rename the branch or edit an open pull request. Check that the existing pull request does not use `Fixes` or `Closes` on the parent.

Create writes that same line. For a module, the version is the one in the consumer `go.mod`, not another published tag that happens to contain the change. For `contrib`, the line is `#10 contrib`, with no status word. If that dependency is not merged, or the required tag is missing or does not contain the merge, create opens a draft and says what is missing. A draft may warn. Mark it ready only after the dependency pull request is merged and, for a module, that exact tag is on the remote. If create could not read a version, add the Depends on line by hand before marking the draft ready.

Check progress with:

```bash
nix run .#pr -- status 123
```

Status reads Git and GitHub. It lists prepared branches and, separately, commits already on the default branch that you have referenced. It does not close the parent issue. Close the parent yourself when every planned pull request has merged and any required module tag exists.

You can run `prepare` again for the same issue. A later run adds work and checks out the next ready module. It does not drop commit references you already saved. Selecting the same commit again does not create a second entry.

To record commits that are already on the default branch, choose `Reference commit(s) on main` (the name follows the repository's default branch). The list shows the 20 newest commits, newest first. Each row has the abbreviated SHA and the subject. Type to filter the list. Space selects, Enter confirms. You can select more than one.

The stored value is the full SHA. The abbreviated SHA is only the label. A later run can add more commits. References are not dependencies. A dependency line still names a pull request and a published module tag. A related commit is older history on the default branch.

Published commits are written into that module's pull request description under `Related commits`. A commit you select is attached to one module. When the issue has one module, that module is used. When it has several, prepare asks which one, or uses the module branch you have checked out. The link uses the full SHA. The label is the short SHA, followed by the commit subject from git. Create includes the commits for that module in the first description. If you select more after the pull request exists, prepare updates that description and leaves the other text in place, including notes you added in the same section. It does not add a comment, and it does not edit a pull request for a different module. The same commit is not listed twice. Commits that are not on the published default branch stay in local state only. If GitHub cannot be updated, the local list is kept.

A row marked `[local only]` is on your local default branch and not on the fetched remote. A row marked `[unverified]` could not be checked against the remote. The helper asks before saving those. It does not describe them as published on GitHub.

A new pull request branch is cut from the remote-tracking branch your default branch follows, after `git fetch` of that remote. Commits that exist only on your local default branch stay there. They are not part of the new branch. If the fetch fails, the helper prints Git's own error and does not create the branch. Fix the remote, then run `git fetch <remote>` and try again. Nothing in your working tree is reset.

If the work already exists, prepare can adopt it:

- a local branch with commits
- a pull request that is already open
- one or more commits that are already on the default branch

Adopting records that work. It does not make a replacement commit or a second pull request.

## Manual workflow

You can do the same work with Git, Go, and GitHub. Fork the repository if you do not have write access, then clone your fork. `pr create` pushes to the remote that matches your fork and opens the pull request on the upstream repository. If those remotes are ambiguous, it stops instead of guessing.

### Branch

```bash
git fetch origin
git checkout -b router/123-add-configurable-timeout origin/main
```

Use `<module>/<issue-number>-<short-description>`. Nested modules keep their path: `middleware/bodylimit/12-handle-repeated-reads`. Repository-wide work uses `contrib/15-simplify-pr-workflow`. Do not prefix the name with `feat/` or `fix/`. One branch contains one module, or `contrib`, not both.

### Change and test

Edit files inside that module. From the module directory:

```bash
go test -C router ./...
```

`go test ./...` at the repository root does not work. There is no root module, and `go.work` does not make `./...` mean "every module".

### Commit

Stage only the module you are committing:

```bash
git add router
git status
git commit --only -- router
```

`git commit` with no path commits every staged file. If `app` was already staged, that commit would include it. `git commit --only -- router` commits the router paths and leaves other staged files staged.

Examples and benchmarks belong with the parent. `git add app` includes `app/examples`. Add one released module at a time: `git add middleware/bodylimit` does not include `middleware/cors`.

Commit messages in this repository look like this:

```text
router: add configurable timeout
```

For a large change, add a blank line and a few bullet points that start with a lowercase verb:

```text
router: add configurable timeout

- read the timeout from route options
- return 504 when the handler exceeds it
```

The first line is short, lowercase, and imperative. The prefix is the released module path (`router`, `middleware/bodylimit`) or `contrib` when the files sit outside every released module. An example or benchmark change uses the parent prefix, such as `app: update blog example` or `router: improve benchmark coverage`. Nix files, workflows, `go.work`, and the root README are `contrib`. A commit is not a release. A change that only touches examples or benchmarks does not by itself call for a new module tag. Older commits may use prefixes such as `nix:` or `docs:`. Leave that history as it is.

If you already committed on `main` or on another branch, do not redo the commit. Open the pull request from that branch, or mention the commit on the issue if it is already on the default branch.

### Push and open the pull request

```bash
git push -u origin HEAD
gh pr create --base main --title "router: add configurable timeout" --body-file /tmp/pr-body.md
```

You can also push and open the pull request on github.com. GitHub loads [`.github/pull_request_template.md`](.github/pull_request_template.md). Fill it in. Delete the HTML comments if you want a shorter page. The policy check ignores those comments.

Use `Refs #123` in **Related Issue**. Use `Closes #124` only when this pull request finishes that sub-issue. Leave the parent issue open until the whole change has landed.

If the pull request is waiting on another module, open it as a draft:

```bash
gh pr create --draft --base main --title "app: use the router timeout" --body-file /tmp/pr-body.md
```

### Update after review

```bash
git add router
git commit --only -- router
git push
```

Force-push only when you and the reviewer have agreed to rewrite history. The default is a new commit.

## Commits

- One module per commit, unless the files truly belong together (a workflow file and the script it runs, for example).
- Keep unrelated edits out. A formatting sweep of another module belongs in its own commit.
- Prefer a small commit a reviewer can read in one sitting.
- If a tool writes the message, read it. Change it when it describes the wrong thing.
- A commit on this repository does not publish a module. Publishing is a tag, and it is a maintainer step. See [Releases](#releases).

`nix run .#commit-check` lists modules with uncommitted changes. `nix run .#commit` walks the ones you select.

## Pull requests

### Title

Use the same shape as a commit:

```text
<module>: <description>
```

`contrib` is the prefix when the change is not inside a Go module.

Examples:

- `router: add configurable timeout`
- `binding: handle invalid values`
- `app: simplify startup lifecycle`
- `middleware/bodylimit: handle repeated reads`
- `app: update blog example`
- `contrib: improve the pull request helper`

`app/examples/02-blog` and `router/benchmarks` are not title prefixes. Use the parent module.

A pull request that is only the app part of a larger issue uses `app:`, not the parent issue's title. Open an issue with the same shape (`app: add generic bind methods to Context`, or `contrib: improve release documentation` when no module owns the request). A sub-issue title uses the module that sub-issue changes. This repository does not rename issues that already exist.

You choose the final title. A suggestion from a tool is only a starting point. Put the kind of change in a GitHub label when you want one. The title does not need `feat`, `fix`, or `docs`.

### Body

The template asks for:

- **Summary.** What changed, and why.
- **Related Issue.** `Refs #123`, or `No related issue (maintenance).` for a maintenance change with no issue.
- **Module scope.** The one module, or `contrib`, and whether the change breaks callers.
- **Dependencies.** Other pull requests or released tags this one needs. `None` when there are none.
- **Testing.** What you ran and what happened.
- **Checklist.**

A pull request that also changes a second module, or mixes a module with `contrib`, is rejected. Split it.

### One issue, several pull requests

Issue #123 can need a binding change and an app change. Prepare creates a sub-issue for each module and a branch for each sub-issue. Both pull requests say `Refs #123`. The binding pull request may say `Closes #124` when it finishes that sub-issue. Do not put `Fixes #123` on either one. The parent stays open until you close it.

```text
Issue #123  app: add generic bind methods to Context
  Sub-issue #124  binding: expose required binding helpers
    branch binding/124-expose-binding-helpers
  Sub-issue #125  app: add generic bind methods
    branch app/125-add-generic-bind-methods
```

A single-module issue has no sub-issue. Its branch uses the issue number directly, such as `app/123-add-generic-bind-methods`.

`contrib` is its own scope. It does not share a pull request with a Go module, and it does not need a module release tag. A dependency on `contrib` is ready when that change is merged.

### Order

Independent modules can proceed at the same time. Binding and logging can have two open pull requests.

When app code calls new router behavior:

1. Merge and, when callers outside this repo need it, tag `router`.
2. Point `app` at that tag.
3. Open or mark the app pull request ready.

Until that tag exists, keep the app pull request as a draft. Passing tests inside this workspace is not enough: `go.work` and `replace` lines compile the local checkout, not the released module.

### Review

CI runs on every pull request, including pull requests from forks. Fix failures by pushing to the same branch. The [PR Policy](#tests-and-quality-checks) check also runs when you edit the title or the body.

Maintainers merge after the required checks are green and the review is done. Merging updates the default branch. It does not create a module tag.

## Tests and quality checks

CI runs these on pull requests and on pushes to `main`:

| Check | Command | Required to pass |
| --- | --- | --- |
| Flake structure | `nix flake check --no-build` | yes |
| Formatting | `nix run .#fmt-check` | yes |
| Module tidy | `nix run .#tidy` | yes, and the tree must be clean afterward |
| Lint | `nix run .#lint` | yes |
| Unit tests with the race detector | `nix run .#test-race` | yes |
| Integration tests | `nix run .#test-integration` | yes |
| Pull request title and body | PR Policy workflow | yes for the rules below |
| Router benchmarks | benchmark workflow, router changes only | yes when that workflow fails |

`nix run .#lint-soft` reports suggestions. A failure there does not fail CI.

Warnings from PR Policy do not fail the check. They cover extra modules, a multi-module pull request with no explanation, a dependency that is still open, and a `go.mod` edit that does not name a dependency. Read them. Fix them when they match the change.

PR Policy fails the check when:

- the title is not `type(scope): description` or `type: description` with a known type
- the prefix is not a Go module path or `contrib`
- **Summary** is empty
- **Related Issue** has no issue number and is not `No related issue (maintenance).`
- **Primary module** is empty or unknown
- a required placeholder such as `Refs #` is still blank

The policy job uses `pull_request` with read-only permissions. It does not run with a privileged token, so a pull request from a fork is checked the same way as one from a branch in this repository.

Maintainers can require the check in a GitHub ruleset. The check name is `PR Policy`. This repository's workflows do not change branch protection or rulesets. Add the check in the GitHub settings if merges should wait for it.

### Manual equivalents

Format and lint need `golangci-lint` and the config files in the repo root. For one module:

```bash
golangci-lint fmt --diff --config .golangci.yaml router/...
golangci-lint run --config .golangci.yaml router/...
go mod tidy -C router
go test -C router ./... -race -count=1
go test -C router ./... -tags=integration -race -count=1
```

Repeat for each module you changed. To list publishable modules the way CI does, skip `examples`, `example`, and run the commands in each directory that contains a `go.mod` you touched. `nix run .#test` walks the modules for you and is what CI matches, including the race detector on `nix run .#test-race`.

## Dependencies across modules

A module's `go.mod` records the released version it builds against. Inside this repository, `replace` lines point those requirements at the neighboring directory, and `go.work` does the same for local commands. Both are local conveniences.

That split has practical consequences:

- Tests here can pass while the released module does not contain your new API.
- `GOWORK=off` turns off `go.work`. It does not remove `replace` lines in `go.mod`.
- A consumer outside the repository only sees a tag on the module proxy.

Before you treat a dependent pull request as ready:

1. The dependency pull request is merged.
2. The module has a tag, such as `router/v0.16.0`, and that tag contains the merge.
3. The consumer's `require` line names that version.

Check the tag from outside the workspace:

```bash
dir=$(mktemp -d)
cd "$dir"
go mod init example.com/consume-router
go get rivaas.dev/router@v0.16.0
```

If `go get` cannot fetch the version, the tag is not published. Keep the consumer pull request in draft.

Release the modules a consumer needs first. Router and binding can be tagged in either order when they do not depend on each other. Tag both before the app module that requires the new versions.

## Releases

Releases are for maintainers. Contributors do not need to tag a module for a pull request to be reviewed or merged.

A release is an annotated Git tag on the default branch:

```text
router/v0.16.0
```

The version is a semantic version, `vMAJOR.MINOR.PATCH`. `nix run .#release` offers a patch, minor, major, or custom number. You choose the bump. The tool does not infer it from commit text. The tag message starts with the module and the version:

```text
router v0.16.0

- add configurable timeout
```

See what is unreleased:

```bash
nix run .#release-check
```

Create tags interactively. The command asks before it tags, and it asks again before it pushes:

```bash
nix run .#release
```

It does not run as part of `nix run .#pr`. Merging a pull request does not run it either.

### Manual release

Fetch tags, read the commits since the last `module/v*` tag, pick the next version, then tag and push that tag only:

```bash
git fetch origin --tags
git log router/v0.15.1..HEAD -- router
git tag -a router/v0.16.0 -m "router v0.16.0"
git push origin router/v0.16.0
```

Confirm the tag on the remote:

```bash
git ls-remote --tags origin 'router/v0.16.0'
```

Then update modules that should require the new version, in a separate commit and pull request.

## Troubleshooting

**The working tree has changes in several modules.**
That is normal. Prepare checks out one module branch in this directory and leaves the other edits in place. By hand, stage and commit only that module's paths.

**Something is already staged.**
`nix run .#commit` commits the selected module with `git commit --only`. Other staged files remain staged. By hand, run `git commit --only -- <module>` after you have checked `git status`.

**The branch already exists.**
`prepare` checks out a branch that already has commits. It does not replace those commits. Pick another name, or adopt that branch if it is the work you want.

**The pull request already exists.**
`create` prints the existing URL and does not open a second one. It updates the related commits section when new published commits were recorded. Push new commits yourself when the branch has moved.

**`gh` says you are not logged in.**
Run `gh auth login` and retry. You can also open the pull request in the browser. The template and the policy check are the same.

**Nix or Cursor is not installed.**
Use the [manual workflow](#manual-workflow). CI does not look at how the branch was prepared.

**The dependency is merged and the consumer tests fail outside the workspace.**
The tag may be missing, or `go.mod` may still describe an older version. Follow [Dependencies across modules](#dependencies-across-modules). A green `go test` in this repository can still be compiling the local `replace` checkout.

**CI failed.**
Open the failing job. Formatting and tidy failures usually mean you should run `nix run .#fmt` or `nix run .#tidy` and commit the result. A policy failure names the title or body line to edit. Push the fix to the same branch.

**The branch conflicts with the default branch.**
Update your branch from the default branch, fix the conflicts in the module you own, and push. Do not merge unrelated modules into the branch to make the conflict go away.

**`prepare` stopped halfway.**
Plans are stored under the Git common directory in `rivaas/pr-state.json`, not on the GitHub issue. Run `nix run .#pr -- status 123`. Prepare checks out the module branch with Git's normal switch, and Git also refuses to overwrite ignored files. If your files would be overwritten, Git's own error is printed and nothing is stashed or deleted. Move those files aside and run prepare again. A new module branch is created from the published default branch. If an older recovery file is still present, prepare stops and tells you how to restore the stash yourself. It does not delete that file, and it does not delete branches or other checkouts.

**`prepare` says it failed to fetch.**
The message includes the remote name and Git's own error. Uncommitted files do not cause that failure. The Nix warning about a dirty Git tree is separate. Check `git remote -v` and `git status -sb`. The branch's upstream remote is the one that is fetched, which is not always `origin`. Run `git fetch <that-remote>` yourself. Until that succeeds, new pull request branches are not created. Referencing local commits still asks for confirmation and records them as unverified or local-only. Your commits and uncommitted files are left where they are.

**You need to close the parent issue.**
`status` tells you when every recorded plan is merged or already on the default branch. Close the issue yourself after you have checked that the feature is actually complete. Sub-issues closing does not close the parent.
