#!/usr/bin/env bash
# Validate pull request title, body, and commit boundaries.
# A pull request may change more than one module. A commit may not.
# Warnings do not fail the check. GitHub Actions passes the event payload.
set -uo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$script_dir/lib.sh"

usage() {
  cat <<'EOF'
Usage: pr-policy.sh --title TITLE --body-file FILE --files-file FILE [options]

Options:
  --draft true|false       Pull request is a draft (default false)
  --repo-root DIR          Repository root used to discover module scopes
  --offline                Accepted for compatibility. This check does not call gh.
  --metadata-only          Check the title, body, and selected files. Skip commits.
  --issue NUMBER           Require Refs or Closes for this issue.
  --closes true|false      With --issue, true requires Closes and false requires Refs.
  --unrun-tests true|false Require "Tests were not run." and an unchecked tests item.

The commit check reads git history when POLICY_BASE_SHA or GITHUB_BASE_REF
is available. POLICY_HEAD_SHA selects the pull request head. Without it, the
check uses HEAD. Merge commits are skipped. A remaining commit must stay in
one module. --metadata-only skips that check.
EOF
}

TITLE=""
BODY_FILE=""
FILES_FILE=""
DRAFT=false
REPO_ROOT="."
METADATA_ONLY=false
EXPECT_ISSUE=""
EXPECT_CLOSES=false
UNRUN_TESTS=false

while [ "$#" -gt 0 ]; do
  case "$1" in
    --title) TITLE="${2:-}"; shift 2 ;;
    --body-file) BODY_FILE="${2:-}"; shift 2 ;;
    --files-file) FILES_FILE="${2:-}"; shift 2 ;;
    --draft) DRAFT="${2:-false}"; shift 2 ;;
    --repo-root) REPO_ROOT="${2:-.}"; shift 2 ;;
    --offline) shift ;;
    --metadata-only) METADATA_ONLY=true; shift ;;
    --issue) EXPECT_ISSUE="${2:-}"; shift 2 ;;
    --closes) EXPECT_CLOSES="${2:-false}"; shift 2 ;;
    --unrun-tests) UNRUN_TESTS="${2:-false}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ -z "$TITLE" ] || [ -z "$BODY_FILE" ] || [ -z "$FILES_FILE" ]; then
  usage >&2
  exit 2
fi
if [ ! -f "$BODY_FILE" ] || [ ! -f "$FILES_FILE" ]; then
  printf 'body file and files list must exist\n' >&2
  exit 2
fi

errors=0
warnings=0

policy_error() {
  errors=$((errors + 1))
  printf '::error::%s\n' "$*"
  printf 'error: %s\n' "$*" >&2
}

policy_warn() {
  warnings=$((warnings + 1))
  printf '::warning::%s\n' "$*"
  printf 'warning: %s\n' "$*" >&2
}

cd "$REPO_ROOT" || {
  printf 'repo root not found: %s\n' "$REPO_ROOT" >&2
  exit 2
}

case "$DRAFT" in
  true|false) ;;
  *)
    printf 'draft must be true or false\n' >&2
    exit 2
    ;;
esac
case "$EXPECT_CLOSES" in
  true|false) ;;
  *)
    printf 'closes must be true or false\n' >&2
    exit 2
    ;;
esac
case "$UNRUN_TESTS" in
  true|false) ;;
  *)
    printf 'unrun-tests must be true or false\n' >&2
    exit 2
    ;;
esac

known_scope() {
  local scope="$1"
  local rev
  if is_contrib "$scope"; then
    return 0
  fi
  if is_auxiliary_dir "$scope"; then
    return 1
  fi
  # Before any commit, a new module exists only as a worktree go.mod.
  # After commits exist, a deleted module still exists in the base revision.
  if [ "$METADATA_ONLY" = true ] && [ -f "${scope}/go.mod" ]; then
    return 0
  fi
  for rev in ${POLICY_HEAD_SHA:-} ${POLICY_BASE_SHA:-} HEAD; do
    [ -n "$rev" ] || continue
    if "$GIT" cat-file -e "${rev}:${scope}/go.mod" 2>/dev/null; then
      return 0
    fi
  done
  return 1
}

summary_text() {
  awk '
    /^# Summary[[:space:]]*$/ { grab = 1; next }
    grab && /^## / { exit }
    grab { print }
  ' "$BODY_FILE" | strip_html_comments
}

section_text() {
  local heading="$1"
  awk -v heading="$heading" '
    $0 == "## " heading { grab = 1; next }
    grab && /^## / { exit }
    grab { print }
  ' "$BODY_FILE"
}

field_value() {
  local label="$1"
  sed -n "s/^\*\*${label}:\*\*[[:space:]]*//p" "$BODY_FILE" | head -1
}

title_generic() {
  local folded
  folded=$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | sed -E 's/^[[:space:]]+//; s/[[:space:]]+$//')
  case "$folded" in
    update|updates|change|changes|fix|fixes|wip) return 0 ;;
  esac
  return 1
}

if [ "${#TITLE}" -lt 12 ] || ! printf '%s\n' "$TITLE" | grep -Eq '[[:space:]]'; then
  policy_error "PR title must be a short sentence that describes the contribution."
elif title_generic "$TITLE"; then
  policy_error "PR title must describe the change. \"${TITLE}\" does not."
fi

summary=$(summary_text | tr -d '[:space:]')
if [ "${#summary}" -lt 10 ]; then
  policy_error "Summary is missing. Replace the HTML comment under \"# Summary\" with a short description of the change."
fi

related=$(section_text "Related Issue")
if printf '%s\n' "$related" | grep -Eq '(Refs|Closes|Fixes|Resolves|Relates to) #[0-9]+'; then
  :
elif printf '%s\n' "$related" | grep -Eq '^No related issue \(maintenance\)\.[[:space:]]*$'; then
  :
else
  policy_error "Related Issue must contain \"Refs #<number>\" (or Closes/Fixes) or the line \"No related issue (maintenance).\" An empty \"Refs #\" does not count."
fi

declare -A scopes_hit=()
while IFS= read -r file; do
  [ -z "$file" ] && continue
  if [ "$METADATA_ONLY" = true ]; then
    POLICY_WORKTREE=1
  fi
  if [ -n "${POLICY_HEAD_SHA:-}" ] || [ -n "${POLICY_BASE_SHA:-}" ]; then
    # shellcheck disable=SC2086
    scope=$(scope_in_revs "$file" ${POLICY_HEAD_SHA:-} ${POLICY_BASE_SHA:-})
  else
    scope=$(scope_in_revs "$file" HEAD)
  fi
  if [ -z "$scope" ]; then
    policy_error "Could not assign \"${file}\" to a module or contrib."
    continue
  fi
  scopes_hit["$scope"]=1
done <"$FILES_FILE"

scope_count=0
scope_list=""
only_scope=""
for _s in "${!scopes_hit[@]}"; do
  scope_count=$((scope_count + 1))
  scope_list="${scope_list}${_s}, "
  only_scope=$_s
done
scope_list=${scope_list%, }

listed=$(field_value "Modules")
if [ -z "$listed" ]; then
  listed=$(field_value "Module")
fi
listed=$(printf '%s' "$listed" | sed 's/[[:space:]]*$//')
if [ -z "$listed" ]; then
  policy_error "Set **Modules:** to the module directories this pull request changes, separated by commas. Use contrib for repository-wide files."
else
  declare -A listed_hit=()
  listed_count=0
  old_ifs=$IFS
  IFS=','
  read -r -a listed_parts <<<"$listed"
  IFS=$old_ifs
  for part in "${listed_parts[@]}"; do
    part=$(printf '%s' "$part" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//')
    [ -n "$part" ] || continue
    if ! known_scope "$part"; then
      policy_error "Module \"${part}\" is not a released module path or contrib. Example and benchmark directories use the parent module."
      continue
    fi
    listed_hit["$part"]=1
    listed_count=$((listed_count + 1))
  done
  for _s in "${!scopes_hit[@]}"; do
    if [ -z "${listed_hit[$_s]:-}" ]; then
      policy_error "The changed files include ${_s}, and **Modules:** does not list it."
    fi
  done
  for part in "${!listed_hit[@]}"; do
    if [ -z "${scopes_hit[$part]:-}" ]; then
      policy_error "**Modules:** lists ${part}, and the changed files do not include it."
    fi
  done
  if [ "$listed_count" -eq 0 ]; then
    policy_error "Set **Modules:** to the module directories this pull request changes."
  fi
fi

if [[ "$TITLE" =~ ^([^[:space:]:]+):[[:space:]]+ ]]; then
  title_scope=${BASH_REMATCH[1]}
  if known_scope "$title_scope"; then
    if [ "$scope_count" -gt 1 ]; then
      policy_error "This pull request changes more than one module (${scope_list}). Its title cannot use the single module prefix \"${title_scope}:\"."
    elif [ -n "$only_scope" ] && [ "$title_scope" != "$only_scope" ]; then
      policy_error "Title prefix is ${title_scope}, but the changed files belong to ${only_scope}."
    fi
  fi
fi

if printf '%s\n' "$TITLE" | prose_has_em_dash; then
  policy_error "The pull request title contains an em dash. Use a period, a comma, a colon, or parentheses."
fi

visible_body=$(strip_html_comments <"$BODY_FILE")
if printf '%s\n' "$visible_body" | prose_has_em_dash; then
  policy_error "The pull request body contains an em dash outside a code block. Use a period, a comma, a colon, or parentheses."
fi
if grep -Fq 'rivaas-scope:' "$BODY_FILE"; then
  policy_error "The pull request body contains a scope marker."
fi

template="$REPO_ROOT/.github/pull_request_template.md"
if [ -f "$template" ]; then
  while IFS= read -r heading; do
    [ -n "$heading" ] || continue
    if ! grep -Fxq -- "$heading" "$BODY_FILE"; then
      policy_error "The pull request body is missing the heading \"${heading}\"."
    fi
  done < <(grep -E '^#{1,3} ' "$template" || true)
  while IFS= read -r item; do
    [ -n "$item" ] || continue
    text=${item#- \[[xX ]\]}
    if [ "$UNRUN_TESTS" = true ] && printf '%s\n' "$text" | grep -qi 'tests pass'; then
      if ! grep -Fq -- "- [ ]${text}" "$BODY_FILE"; then
        policy_error "The tests checklist item stays unchecked because tests were not run."
      fi
      continue
    fi
    if ! grep -Fq -- "- [ ]${text}" "$BODY_FILE" \
      && ! grep -Fq -- "- [x]${text}" "$BODY_FILE" \
      && ! grep -Fq -- "- [X]${text}" "$BODY_FILE"; then
      policy_error "A checklist item is missing: ${item}"
    fi
  done < <(grep -E '^- \[[ xX]\]' "$template" || true)
fi

testing=$(printf '%s\n' "$visible_body" | awk '
  $0 == "## Testing" { grab = 1; next }
  grab && /^## / { exit }
  grab { print }
')
testing_flat=$(printf '%s\n' "$testing" | tr -d '[:space:]')
if [ -z "$testing_flat" ]; then
  policy_error "Testing is empty. Say what was run, or write \"Tests were not run.\""
elif [ "$UNRUN_TESTS" = true ]; then
  case "$testing" in
    *"Tests were not run."*) ;;
    *) policy_error "The testing section must say \"Tests were not run.\"" ;;
  esac
  if printf '%s\n' "$testing" | grep -Eqi 'all tests passed|tests passed|ci passed|coverage is'; then
    policy_error "The testing section reports a result that was not run."
  fi
fi

if [ -n "$EXPECT_ISSUE" ]; then
  if [ "$EXPECT_CLOSES" = true ]; then
    ref_line="Closes #${EXPECT_ISSUE}"
  else
    ref_line="Refs #${EXPECT_ISSUE}"
  fi
  if ! grep -Fxq -- "$ref_line" "$BODY_FILE"; then
    policy_error "The related issue line is not ${ref_line}."
  fi
  if grep -Fvx -- "$ref_line" "$BODY_FILE" | grep -Eqi '(fixes|closes|resolves) #[0-9]+'; then
    policy_error "The body closes an issue that was not confirmed."
  fi
fi

modules_file=$(mktemp)
for _s in "${!scopes_hit[@]}"; do
  printf '%s\n' "$_s"
done >"$modules_file"
while IFS= read -r problem; do
  [ -n "$problem" ] || continue
  code=${problem%%$'\t'*}
  detail=${problem#*$'\t'}
  [ "$detail" = "$problem" ] && detail=""
  case "$code" in
    empty)
      policy_error "Breaking Changes is empty. Describe each break, say what is still uncertain, or write \"None.\""
      ;;
    not-a-list)
      policy_error "Breaking Changes needs one bullet per break, or the line \"None.\" Headings and alerts do not replace that description."
      ;;
    none-mixed)
      policy_error "None. cannot appear with breaking-change bullets, module headings, or a migration alert."
      ;;
    unknown-module)
      policy_error "Breaking Changes names \"${detail}\", which is not one of the changed modules."
      ;;
    duplicate-module)
      policy_error "Breaking Changes repeats the module \"${detail}\"."
      ;;
    ungrouped)
      policy_error "A pull request that changes more than one module must put each breaking change under that module's heading."
      ;;
    headings-only)
      policy_error "Breaking Changes has a heading for \"${detail}\" and no bullet under it."
      ;;
    alert-without-breaks)
      policy_error "A migration alert must follow that module's breaking-change bullets."
      ;;
    bullet-after-alert)
      policy_error "A breaking-change bullet appears after that module's migration alert. Put every bullet for the module first, then at most one alert."
      ;;
    duplicate-alert)
      policy_error "A module has more than one migration alert. Use one alert after that module's bullets."
      ;;
    empty-alert)
      policy_error "A migration alert has no guidance. Remove the alert, or write the migration."
      ;;
    repeated-label)
      policy_error "A migration alert repeats the Migration heading. Use one heading, and put extra steps in one bullet list."
      ;;
    missing-label)
      policy_error "A migration alert needs one **Migration** heading."
      ;;
    nested)
      policy_error "A migration alert is nested in a list. Place the alert after that module's bullets."
      ;;
    mkdocs)
      policy_error "Use a GitHub alert (> [!TIP]) for migration guidance. MkDocs admonition syntax is not accepted."
      ;;
    *)
      policy_error "Breaking Changes is not valid (${code})."
      ;;
  esac
done < <(printf '%s\n' "$visible_body" | breaking_structure_problems "$modules_file")
rm -f -- "$modules_file"

depends=$(field_value "Depends on")
depends=$(printf '%s' "$depends" | sed 's/[[:space:]]*$//')
if [ -z "$depends" ]; then
  policy_warn "Add **Depends on:** None, or name another pull request this one waits on. A module release tag is not required to open the pull request."
fi

gomod_changed=0
if grep -Eq '(^|/)go\.mod$' "$FILES_FILE"; then
  gomod_changed=1
fi
if [ "$gomod_changed" -eq 1 ]; then
  policy_warn "A go.mod file changed. Confirm the required versions before release. Opening this pull request does not publish a module."
fi

# One module per non-merge commit. The pull request may contain several.
# POLICY_HEAD_SHA is the pull request head. GitHub's checkout is a synthetic
# merge, so the commit walk must not use that merge as the contribution.
check_commit_modules() {
  local base="" tip="HEAD" commit parents parent file scope scopes n saw=0
  if [ "$METADATA_ONLY" = true ]; then
    return 0
  fi
  if [ -n "${GITHUB_ACTIONS:-}" ] && { [ -z "${POLICY_BASE_SHA:-}" ] || [ -z "${POLICY_HEAD_SHA:-}" ]; }; then
    policy_error "GitHub Actions did not provide POLICY_BASE_SHA and POLICY_HEAD_SHA."
    return
  fi
  if [ -n "${POLICY_BASE_SHA:-}" ]; then
    base=$POLICY_BASE_SHA
  elif [ -n "${GITHUB_BASE_REF:-}" ]; then
    if "$GIT" rev-parse --verify --quiet "origin/${GITHUB_BASE_REF}^{commit}" >/dev/null 2>&1; then
      base="origin/${GITHUB_BASE_REF}"
    elif "$GIT" rev-parse --verify --quiet "${GITHUB_BASE_REF}^{commit}" >/dev/null 2>&1; then
      base="${GITHUB_BASE_REF}"
    fi
  fi
  if [ -n "${POLICY_HEAD_SHA:-}" ]; then
    tip=$POLICY_HEAD_SHA
  fi
  if [ -z "$base" ]; then
    return 0
  fi
  if ! "$GIT" rev-parse --verify --quiet "${base}^{commit}" >/dev/null 2>&1 \
    || ! "$GIT" rev-parse --verify --quiet "${tip}^{commit}" >/dev/null 2>&1; then
    policy_error "The pull request commit range ${base}...${tip} is not in this checkout."
    return
  fi
  while IFS= read -r commit; do
    [ -n "$commit" ] || continue
    parents=$("$GIT" rev-list --parents -n 1 "$commit" 2>/dev/null || true)
    # shellcheck disable=SC2086
    set -- $parents
    if [ "$#" -gt 2 ]; then
      continue
    fi
    parent=${2:-}
    scopes=" "
    n=0
    while IFS= read -r -d '' file; do
      [ -n "$file" ] || continue
      if [ -n "$parent" ]; then
        scope=$(scope_in_revs "$file" "$commit" "$parent")
      else
        scope=$(scope_in_revs "$file" "$commit")
      fi
      [ -n "$scope" ] || scope="(unknown)"
      case "$scopes" in
        *" $scope "*) ;;
        *)
          scopes="${scopes}${scope} "
          n=$((n + 1))
          ;;
      esac
    done < <("$GIT" diff-tree --no-commit-id --name-only -z -r "$commit")
    saw=1
    if [ "$n" -eq 0 ]; then
      policy_error "Commit ${commit} does not change a file."
    elif [ "$n" -gt 1 ]; then
      policy_error "Commit ${commit} changes more than one module (${scopes# }). Split that commit. The pull request can still contain both modules."
    fi
  done < <("$GIT" rev-list --no-merges --reverse --right-only "${base}...${tip}" 2>/dev/null || true)
  if [ -n "${GITHUB_ACTIONS:-}" ] && [ "$saw" -eq 0 ] && grep -q '[^[:space:]]' "$FILES_FILE"; then
    policy_error "The commit range ${base}...${tip} has no contribution commits, but the pull request changes files."
  fi
}

check_commit_modules

if [ "$errors" -gt 0 ]; then
  printf 'PR policy failed with %s error(s) and %s warning(s).\n' "$errors" "$warnings" >&2
  exit 1
fi
if [ "$warnings" -gt 0 ]; then
  printf 'PR policy passed with %s warning(s).\n' "$warnings"
else
  printf 'PR policy passed.\n'
fi
exit 0
