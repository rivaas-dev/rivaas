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
  --draft true|false     Pull request is a draft (default false)
  --repo-root DIR        Repository root used to discover module scopes
  --offline              Accepted for compatibility. This check does not call gh.

The commit check reads git history when POLICY_BASE_SHA or GITHUB_BASE_REF
is available. POLICY_HEAD_SHA selects the pull request head. Without it, the
check uses HEAD. Merge commits are skipped. A remaining commit must stay in
one module.
EOF
}

TITLE=""
BODY_FILE=""
FILES_FILE=""
DRAFT=false
REPO_ROOT="."

while [ "$#" -gt 0 ]; do
  case "$1" in
    --title) TITLE="${2:-}"; shift 2 ;;
    --body-file) BODY_FILE="${2:-}"; shift 2 ;;
    --files-file) FILES_FILE="${2:-}"; shift 2 ;;
    --draft) DRAFT="${2:-false}"; shift 2 ;;
    --repo-root) REPO_ROOT="${2:-.}"; shift 2 ;;
    --offline) shift ;;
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

known_scope() {
  local scope="$1"
  if is_contrib "$scope"; then
    return 0
  fi
  if is_auxiliary_dir "$scope"; then
    return 1
  fi
  "$GIT" cat-file -e "HEAD:${scope}/go.mod" 2>/dev/null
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
  scope=$(scope_in_revs "$file" HEAD)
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

while IFS= read -r problem; do
  [ -n "$problem" ] || continue
  case "$problem" in
    empty)
      policy_error "A migration alert has no guidance. Remove the alert, or write the migration."
      ;;
    nested)
      policy_error "A migration alert is nested in a list. Place the alert after that module's bullets."
      ;;
    repeated-label)
      policy_error "A migration alert repeats the Migration heading. Use one heading, and put extra steps in one bullet list."
      ;;
    missing-label)
      policy_error "A migration alert needs one **Migration** heading."
      ;;
    mkdocs)
      policy_error "Use a GitHub alert (> [!TIP]) for migration guidance. MkDocs admonition syntax is not accepted."
      ;;
    *)
      policy_error "The migration alert is not valid (${problem})."
      ;;
  esac
done < <(printf '%s\n' "$visible_body" | tip_alert_problems)

breaking=$(printf '%s\n' "$visible_body" | breaking_prose)
breaking_flat=$(printf '%s\n' "$breaking" | tr -d '[:space:]')
if [ -z "$breaking_flat" ]; then
  policy_error "Breaking Changes is empty. Describe each break, say what is still uncertain, or write \"None.\" HTML comments and alert markers do not count."
elif ! printf '%s\n' "$breaking" | grep -Eq '^[-*] '; then
  if ! printf '%s\n' "$breaking" | grep -Eq '^None\.[[:space:]]*$'; then
    policy_error "Breaking Changes needs one bullet per break, or the line \"None.\" An alert does not replace that description."
  fi
fi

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
