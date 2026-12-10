# Contributing to Rivaas

Rivaas is a multi-module Go repository. Each module has its own `go.mod`, its own version, and its own Git tag. A change in one module lands in its own commit. One issue uses one branch and one pull request, including when that issue changes several modules.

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

You also need Git. To open a pull request from the terminal, install the [GitHub CLI](https://cli.github.com/) (`gh`) and run `gh auth login`. The GitHub website works without `gh`. `nix run .#release` needs `gh` as well, because it opens the draft release.

Nix is the recommended way to get the same tools CI uses. From the repository root:

```bash
nix develop
```

The development shell provides Go 1.27, `golangci-lint`, `git`, `gh`, `gum`, and `jq`. `nix run .#pr -- create` asks Cursor Agent for the branch name, one commit message per module, and the pull request text. That command stops when Agent is missing or its text cannot be used. `nix run .#commit` is `forge commit`. It needs a terminal. It asks Cursor Agent for a message, and you can type that message yourself. `nix run .#release` asks Agent for the release highlights and the module notes when you release at least one module. That command stops when Agent is missing or the text cannot be used. Publishing the GitHub Release stays a separate step on GitHub.

These commands are the helpers. They are not required:

```bash
nix run .#commit-check
nix run .#forge -- commit
nix run .#commit
nix run .#pr -- create 123
nix run .#pr -- status 123
nix run .#release-check
nix run .#release
```

Pass arguments after `--`. Nix otherwise treats them as its own flags.

## Nix workflow

Start from an existing GitHub issue, on the published default branch, with the related edits in the worktree. The helper does not create the issue, and it does not publish a module.

```bash
nix run .#pr -- create 123
```

The command reads the issue and lists every module with uncommitted changes, including `contrib` for repository-wide files. It shows staged, modified, and untracked counts. Pick the modules that belong to this issue. Modules you do not pick stay uncommitted, including files that are already staged.

Cursor Agent then writes four things from the selected diffs: a branch slug, one commit message per selected module, a pull request title, and a pull request body. The body follows `.github/pull_request_template.md`, which the command reads when it runs. The issue text is context. You can edit a suggestion after Agent has produced it. The command asks whether the pull request finishes the issue. Yes uses `Closes #123`. No uses `Refs #123` and leaves the issue open.

Agent has to be logged in. If Agent is missing, the call fails, or the text is not usable, the command stops and leaves the worktree as it is. There is no generic title or commit message. Sign in with `cursor-agent login` when Agent asks, then run the command again.

After you confirm, the command creates one branch named `issue/123-<slug>`, commits each selected module on that branch, checks the result, pushes the branch, and opens one pull request. The branch belongs to the issue. A module name is not part of the branch. Commit messages still start with the module path, such as `router: add configurable timeout`. The pull request title describes the whole change and does not have to start with one module name.

One selected module and ten selected modules use this same command. Each selected module gets one commit. A commit does not mix modules. The pull request contains all of those commits. CI runs on that pull request. The command does not wait for a module tag, and it does not open a draft because another selected module is unpublished.

`nix run .#commit` is still the tool for a commit you make yourself. It commits with `git commit --only`, so staged files from another module stay staged. `create` uses the same rule for the commits it makes. A file that has both staged and unstaged edits in a selected module is committed as the current file contents.

Cancel before the confirmation and nothing is branched, committed, or pushed. If the command stops after the branch exists, run it again. It keeps a commit only when that commit's contents match the reviewed changes, continues with the remaining modules, and does not open a second pull request when one already exists. A mismatch stops the command and leaves the commit in place. Before the push, the complete diff from the reviewed base to the branch tip must match the reviewed changes, so a merge commit cannot add or alter content. It does not amend, squash, or force-push. Selected diffs and prompts stay in a private temporary directory that is removed when the command exits. A kill that cannot be caught, or a crash, can leave that directory behind.

Check the saved progress with:

```bash
nix run .#pr -- status 123
```

Status reads the local state file. It does not change Git or GitHub.

Publishing a module is a later maintainer step. See [Releases](#releases). Merging the pull request does not create a tag.

## Manual workflow

You can do the same work with Git, Go, and GitHub. Fork the repository if you do not have write access, then clone your fork. `pr create` pushes to the remote that matches your fork and opens the pull request on the upstream repository. If those remotes are ambiguous, it stops instead of guessing.

### Branch

```bash
git fetch upstream
git checkout -b issue/123-add-configurable-timeout upstream/main
```

Use `issue/<issue-number>-<short-description>`. The branch is for the issue, so the name does not start with a module. Do not prefix it with `feat/` or `fix/`. One issue uses one branch, including when the branch commits more than one module.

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
git push -u upstream HEAD
gh pr create --base main --title "Add a configurable router timeout" --body-file /tmp/pr-body.md
```

You can also push and open the pull request on github.com. GitHub loads [`.github/pull_request_template.md`](.github/pull_request_template.md). The HTML comments under each heading say what to write. They do not appear on the pull request page, and they do not count as content. Delete them when the sections are filled in.

Use `Refs #123` in **Related Issue**. Use `Closes #123` only when this pull request finishes that issue. The helper asks before it writes `Closes`. It does not close the issue while creating the pull request.

Opening the pull request does not wait for a module release. Publish tags later, from the default branch, with the release helper.

### Update after review

```bash
git add router
git commit --only -- router
git push
```

Force-push only when you and the reviewer have agreed to rewrite history. The default is a new commit.

## Commits

- One module per commit. A workflow file and the script it runs can share a commit when both are `contrib`. Two modules do not share a commit.
- Keep unrelated edits out. A formatting sweep of another module belongs in its own commit.
- Prefer a small commit a reviewer can read in one sitting.
- If a tool writes the message, read it. Change it when it describes the wrong thing.
- A commit on this repository does not publish a module. Publishing is a tag, and it is a maintainer step. See [Releases](#releases).

`nix run .#commit-check` lists modules with uncommitted changes. `nix run .#forge -- commit` and `nix run .#commit` walk the ones you select. Both need a terminal. Without one, the command stops before it calls Cursor Agent or changes the repository.

Cursor Agent with the `auto` model and your existing login is the default. None of these variables are required:

```bash
export RIVAAS_FORGE_AI_PROVIDER=cursor
export RIVAAS_FORGE_AI_MODEL=auto

# Optional: Cursor API key
# export RIVAAS_FORGE_AI_API_KEY=...
```

## Pull requests

### Title

Describe the whole contribution in one short sentence. A pull request that changes several modules does not start with one module name.

Examples:

- `Add a configurable router timeout`
- `Prevent internal error exposure and separate status resolution`
- `Handle repeated reads in the body limit middleware`

Commit messages still use `<module>: <description>`. `contrib` is the commit prefix when the change is not inside a Go module. `app/examples/02-blog` and `router/benchmarks` use the parent module in the commit prefix. They are not separate modules.

You choose the final title. A suggestion from a tool is only a starting point. The title does not need `feat`, `fix`, or `docs`.

### Body

The template in [`.github/pull_request_template.md`](.github/pull_request_template.md) is the authoring contract. A pull request opened by hand and the text written by Cursor Agent both follow it. The HTML comments are the section instructions. The command sends that file to Agent and does not keep a second copy of those instructions.

The sections are:

- **Summary.** What changed, and why.
- **Related Issue.** `Refs #123`, `Closes #123` when this pull request finishes that issue, or `No related issue (maintenance).` for maintenance with no issue.
- **Modules.** Every module the pull request changes, separated by commas. Use `contrib` for repository-wide files.
- **Breaking Changes.** One bullet for each incompatible public API or behavior change. When more than one module has a break, group the bullets under a `###` heading for that module. Use inline code for API names. If a caller has to change something, put one GitHub tip after that module's bullets:

  ```markdown
  > [!TIP]
  > **Migration**
  >
  > Resolve the HTTP status before calling `Format(req, status, err)`.
  ```

  Several instructions are bullets inside that same alert. Name the API in each instruction. Each alert contains only the steps for that module. Do not add an empty alert, and do not put the alert inside a bullet. A module gets at most one alert, and only after its bullets. Do not add another break after that alert. A module with no break needs no heading. If nothing breaks, write `None.` and nothing else in that section.
- **Dependencies.** `None` unless this pull request waits on another pull request. A module tag is not required here.
- **Testing.** What was run, and what happened. If nothing was run, write `Tests were not run.` Do not check the tests item unless the tests were run.
- **Checklist.** Check an item only when it is true.

Do not use an em dash in the title, the body, or a commit message. A hyphen in a name or a flag is fine.

A pull request may change more than one module. A commit that mixes two modules is rejected. List every changed module in **Modules**.

### One issue, one pull request

Issue #123 can need a binding change and an app change. Both land on one branch and in one pull request:

```text
Issue #123
  branch issue/123-add-generic-bind-methods
    commit  binding: expose required binding helpers
    commit  app: add generic bind methods
    pull request  one description for both commits
```

`contrib` can be one of those commits when the issue also changes repository-wide files. It does not need its own pull request, and it does not need a module tag.

### Order

The helper commits a selected module before a selected module that requires it, when `go.mod` says so. That order is only the commit order. It does not wait for a merge or a tag. Release the modules after the pull request is merged, as a separate step. Passing tests in this workspace still use `go.work` and local `replace` lines. Callers outside this repo need the published tag.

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

Warnings from PR Policy do not fail the check. They cover a missing **Depends on** line and a changed `go.mod`. Read them. Fix them when they match the change.

PR Policy fails the check when:

- the title is not a short sentence, or it uses one module prefix while the pull request changes several modules
- **Summary** is empty
- **Related Issue** has no issue number and is not `No related issue (maintenance).`
- **Modules** does not match the changed files
- **Breaking Changes** is empty, mixes `None.` with a break or a migration alert, or leaves a multi-module change ungrouped
- a migration alert is empty, nested, repeated for one module, placed before that module's bullets, or followed by another breaking-change bullet for the same module
- a commit changes more than one module

`nix run .#pr -- create` runs these body and file checks before it creates a branch. The commit check runs after the commits exist and before the push.

The policy job passes the pull request base and head commits from the GitHub event. It checks those commits, not GitHub's synthetic merge commit. It does not run the pull request's tests or scripts. Lint, unit tests, integration tests, and the race detector stay separate required checks.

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

Releases are for maintainers. Contributors do not tag a module for a pull request to be reviewed or merged.

Rivaas has two kinds of release.

A module release is an annotated Git tag. Publishing that tag is what makes the version available to `go get`. The version is semantic, `vMAJOR.MINOR.PATCH`. The tag name is the module path plus the version:

```text
router/v0.16.0
middleware/cors/v0.4.0
```

`nix run .#release` offers a patch, minor, major, or custom number. You choose the bump. The tool does not infer it from commit text. Only the modules you select get a new tag. The tag message starts with the module and the version:

```text
router v0.16.0

- add configurable timeout
```

A project release is a calendar version for the repository as a whole. It does not replace module tags, and `go get` does not use it. The version is `YYYY.M.D`. When you cut more than one project release on the same UTC day, the later ones add a micro number: `YYYY.M.D.MICRO`. The month and the day are not zero-padded. The first release of a UTC day has no micro number. The second is `.1`, and each later one is one higher. The next UTC day starts again without a micro number.

```text
2026.12.4
2026.12.4.1
2026.12.5
```

The repository does not set a timezone for releases, so the date is UTC. The command reads that date once per run. It chooses the next version from the `release-*` tags that already exist. It compares the numbers, not the text, and it ignores module tags and older root tags such as `v1.0.0`.

The project tag is annotated:

```text
release-2026.12.4
```

The message is the title, then the modules tagged in that run, in alphabetical order:

```text
Rivaas 2026.12.4

Modules:
- errors v0.8.0
- router v0.16.0
```

Unchanged modules are not listed. If you publish no module tags, the message is only the title. The tag points at the commit you are releasing. Run the command from the published default branch, with that branch matching the remote. Signing follows your existing Git tag settings. The command does not pass `-s` or `--no-sign`.

See what is unreleased:

```bash
nix run .#release-check
```

Prepare a release:

```bash
nix run .#release
```

You need `gh auth login`. When at least one module is included, Cursor Agent writes the highlights, the module notes, and the migration text. The command stops if Agent is missing or the text does not match [`.github/release_notes.schema.json`](.github/release_notes.schema.json). Headings, tables, and section order come from [`.github/release_template.md`](.github/release_template.md). Agent does not choose that layout.

The notes list every releasable module. A module tagged in this run is New or Updated. The others are Unchanged, including a module you left unselected. A module that has never been tagged, and that you do not select, shows N/A for both versions. Compare links are ordinary GitHub links between two tags. They are not limited to that module's directory. A nested module stays separate. Files under `middleware/cors` are not counted as changes in another module.

[`.github/release.yml`](.github/release.yml) is GitHub's release note configuration. The command uses it to group pull requests. A pull request is included when one of its commits is in a module you are releasing, and the same pull request is listed once.

The command writes `release-notes.md` and `release-manifest.json` for the draft. It does not commit those files. It creates the module tags and the project tag, then pushes only those tags with `git push --atomic`. It opens a GitHub draft on the project tag and uploads the two files. It does not publish the release. The draft URL is printed at the end. You review the draft and publish it on GitHub.

Create the draft after the project tag is on the remote. GitHub leaves a draft untagged when the tag does not exist yet, and publishing that draft does not attach your signed tag. The command pushes the tags first, then opens the draft with `gh release create --verify-tag`, so the draft uses the tag you just pushed.

GitHub can freeze a published release. In the repository settings, under Releases, choose Enable release immutability before you publish if this release should keep its tag and assets. The command does not change repository settings. The protection applies to releases you publish after you turn it on. GitHub still lets you edit the title and the notes on the release page. `release-notes.md` is the copy prepared by the command, and that file is what immutability locks. Module tags stay under your control either way.

Each run is independent. The command does not look for an old draft, and it does not continue a run that stopped halfway. The next calendar version comes from the project tags that exist now. If a push or a draft fails, the command stops. It does not delete tags or drafts. Clean those up yourself when you need to.

You can prepare a project release when every module is already current. That run creates the project tag and the draft, and it does not add module tags.

It does not run as part of `nix run .#pr`. Merging a pull request does not run it either.

### Manual release

Fetch tags, read the commits since the last `module/v*` tag, pick the next version, then tag and push that tag only:

```bash
git fetch origin --tags
git log router/v0.15.1..HEAD -- router
git tag -a router/v0.16.0 -m "router v0.16.0"
git push origin router/v0.16.0
```

A project tag, when you cut one by hand:

```bash
git tag -a release-2026.12.4 -m "Rivaas 2026.12.4"
git push origin release-2026.12.4
```

Open the draft on GitHub after that tag is on the remote. Confirm the tag:

```bash
git ls-remote --tags origin 'router/v0.16.0'
```

Then update modules that should require the new version, in a separate commit and pull request.

## Troubleshooting

**The working tree has changes in several modules.**
Select only the modules that belong to the issue. The others stay uncommitted. By hand, commit one module at a time with `git commit --only -- <path>`.

**Something is already staged.**
`create` and `nix run .#commit` commit the selected module with `git commit --only`. Staged files from another module stay staged.

**The branch already exists.**
`create` resumes the recorded branch. It does not replace commits, and it does not rename the branch.

**The pull request already exists.**
`create` prints the existing URL and does not open a second one.

**`gh` says you are not logged in.**
Run `gh auth login` and retry. You can also open the pull request in the browser. The template and the policy check are the same.

**Cursor Agent is not available.**
`create` stops before it branches or commits. Sign in, or use the [manual workflow](#manual-workflow). CI does not look at how the branch was prepared.

**The consumer tests fail outside the workspace.**
The tag may be missing, or `go.mod` may still describe an older version. Follow [Dependencies across modules](#dependencies-across-modules). A green `go test` in this repository can still be compiling the local `replace` checkout. That check is part of release, not part of opening the pull request.

**CI failed.**
Open the failing job. Formatting and tidy failures usually mean you should run `nix run .#fmt` or `nix run .#tidy` and commit the result. A policy failure names the title, body, or commit to edit. Push the fix to the same branch.

**The branch conflicts with the default branch.**
Update your branch from the default branch and push. Do not force-push unless you and the reviewer have agreed to rewrite history.

**`create` stopped halfway.**
Progress is stored under the Git common directory in `rivaas/pr-state.json`, not on the GitHub issue. Run `nix run .#pr -- status 123`, then run `create` again. It keeps the commits it recorded. It does not amend them, and it does not delete the branch.

**`nix run .#release` stopped after creating a tag.**
The command does not delete tags or drafts. Read the error, fix the repository by hand, and run it again. The next run uses the tags that exist then. It does not resume the run that stopped.

**You need to close the issue.**
Use `Closes #123` only when the pull request finishes the issue. Close the issue yourself when the work has merged and you have checked that the feature is complete.
