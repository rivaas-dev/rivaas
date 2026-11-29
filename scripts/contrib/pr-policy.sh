#!/usr/bin/env bash
# Validate pull request title and body. Warnings do not fail the check.
# GitHub Actions passes the event payload. Tests pass files.
set -uo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$script_dir/lib.sh"

GH="${GH:-gh}"

usage() {
  cat <<'EOF'
Usage: pr-policy.sh --title TITLE --body-file FILE --files-file FILE [options]

Options:
  --draft true|false     Pull request is a draft (default false)
  --repo-root DIR        Repository root used to discover module scopes
  --dep NUMBER=STATE     Dependency state (OPEN, DRAFT, MERGED, CLOSED, UNKNOWN)
  --offline              Do not call gh

STATE examples: OPEN, DRAFT, MERGED, CLOSED, UNKNOWN
EOF
}

TITLE=""
BODY_FILE=""
FILES_FILE=""
DRAFT=false
REPO_ROOT="."
OFFLINE=0
declare -A DEP_STATE=()

while [ "$#" -gt 0 ]; do
  case "$1" in
    --title) TITLE="${2:-}"; shift 2 ;;
    --body-file) BODY_FILE="${2:-}"; shift 2 ;;
    --files-file) FILES_FILE="${2:-}"; shift 2 ;;
    --draft) DRAFT="${2:-false}"; shift 2 ;;
    --repo-root) REPO_ROOT="${2:-.}"; shift 2 ;;
    --offline) OFFLINE=1; shift ;;
    --dep)
      pair="${2:-}"
      DEP_STATE["${pair%%=*}"]="${pair#*=}"
      shift 2
      ;;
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

known_scope() {
  local scope="$1"
  if is_contrib "$scope"; then
    return 0
  fi
  if is_auxiliary_dir "$scope"; then
    return 1
  fi
  [ -f "$scope/go.mod" ]
}

strip_html_comments() {
  awk '
    BEGIN { comment = 0 }
    {
      line = $0
      out = ""
      while (length(line) > 0) {
        if (comment) {
          i = index(line, "-->")
          if (i == 0) {
            line = ""
            break
          }
          line = substr(line, i + 3)
          comment = 0
        } else {
          i = index(line, "<!--")
          if (i == 0) {
            out = out line
            line = ""
            break
          }
          out = out substr(line, 1, i - 1)
          line = substr(line, i + 4)
          comment = 1
        }
      }
      if (!comment) print out
    }
  '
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

title_re='^[^[:space:]:]+: [^[:space:]].{2,}$'
title_scope=""

if ! printf '%s\n' "$TITLE" | grep -Eq "$title_re"; then
  policy_error "PR title must look like \"app: add generic bind methods\" or \"contrib: improve the pull request helper\"."
else
  title_scope=${TITLE%%:*}
  if ! known_scope "$title_scope"; then
    policy_error "Prefix \"${title_scope}\" is not a released module path or contrib. Example and benchmark directories use the parent module, such as app or router."
    title_scope=""
  fi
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

if printf '%s\n' "$related" | grep -Eq '(Fixes|Closes|Resolves) #[0-9]+' \
  && printf '%s\n' "$related" | grep -Eq 'parent issue|Fixes #[0-9]+'; then
  :
fi

primary=$(field_value "Module")
if [ -z "$primary" ]; then
  primary=$(field_value "Primary module")
fi
primary=$(printf '%s' "$primary" | sed 's/[[:space:]]*$//')
if [ -z "$primary" ]; then
  policy_error "Set **Module:** to the module directory (for example router or middleware/bodylimit) or contrib."
elif ! known_scope "$primary"; then
  policy_error "Module \"${primary}\" is not a released module path or contrib. Example and benchmark directories use the parent module."
fi

if [ -z "$(field_value "Breaking changes")" ]; then
  policy_warn "Add **Breaking changes:** (No, or a short description) so reviewers can see the release impact."
fi

depends=$(field_value "Depends on")
depends=$(printf '%s' "$depends" | sed 's/[[:space:]]*$//')
depends_norm=$(printf '%s' "$depends" | tr '[:upper:]' '[:lower:]')

# Print "STATE<TAB>merge-sha". A function-local assignment would not survive the return.
lookup_dep() {
  local num="$1"
  if [ -n "${DEP_STATE[$num]:-}" ]; then
    printf '%s\t\n' "${DEP_STATE[$num]}"
    return 0
  fi
  if [ "$OFFLINE" -eq 1 ]; then
    printf '%s\t\n' UNKNOWN
    return 0
  fi
  local raw oid state
  local -a repo_flag=()
  if [ -n "${GITHUB_REPOSITORY:-}" ]; then
    repo_flag=(--repo "$GITHUB_REPOSITORY")
  fi
  if ! raw=$("$GH" pr view "$num" "${repo_flag[@]}" --json state,isDraft,mergeCommit 2>/dev/null); then
    printf '%s\t\n' UNKNOWN
    return 0
  fi
  oid=$(printf '%s' "$raw" | "$JQ" -r '.mergeCommit.oid // empty')
  state=$(printf '%s' "$raw" | "$JQ" -r 'if .isDraft then "DRAFT" else .state end')
  printf '%s\t%s\n' "$state" "$oid"
}

# 0 and REQ_VERSION set. 1 missing require. 2 unreadable. 3 not a release tag.
# go mod edit -json reads the file and does not download or rewrite it.
required_version() {
  local primary="$1"
  local unit="$2"
  local dep_json path cons_json
  REQ_VERSION=""
  [ -f "$primary/go.mod" ] || return 0
  [ "$primary" = "$unit" ] && return 0
  [ -f "$unit/go.mod" ] || return 2
  command -v "$GOCMD" >/dev/null 2>&1 || return 2
  dep_json=$("$GOCMD" mod edit -json "$unit/go.mod") || return 2
  path=$(printf '%s' "$dep_json" | "$JQ" -r '.Module.Path // empty')
  [ -n "$path" ] || return 2
  cons_json=$("$GOCMD" mod edit -json "$primary/go.mod") || return 2
  REQ_VERSION=$(printf '%s' "$cons_json" | "$JQ" -r --arg p "$path" '[.Require[]? | select(.Path == $p) | .Version][0] // empty')
  [ -n "$REQ_VERSION" ] || return 1
  if ! printf '%s\n' "$REQ_VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; then
    return 3
  fi
  if printf '%s\n' "$REQ_VERSION" | grep -Eq -- '-[0-9]{14}-'; then
    return 3
  fi
  return 0
}

# 0 when every changed file belongs to want. 1 mismatch (DEP_BAD_SCOPE). 2 unreadable.
dep_changed_scope() {
  local num="$1"
  local want="$2"
  local merge="$3"
  local raw file scope
  DEP_BAD_SCOPE=""
  [ -n "${POLICY_REPO:-}" ] || return 2
  [ -n "$merge" ] || return 2
  raw=$(mktemp)
  if ! "$GH" api --paginate "repos/${POLICY_REPO}/pulls/${num}/files" >"$raw" 2>/dev/null; then
    rm -f -- "$raw"
    return 2
  fi
  if ! "$JQ" -e -s 'any(.[]; type == "array" and length > 0)' "$raw" >/dev/null 2>&1; then
    rm -f -- "$raw"
    return 2
  fi
  while IFS= read -r file; do
    [ -n "$file" ] || continue
    scope=$(scope_in_revs "$file" "$merge" "${BASE_REMOTE_SHA:-}")
    if [ "$scope" != "$want" ]; then
      DEP_BAD_SCOPE=$scope
      rm -f -- "$raw"
      return 1
    fi
  done < <("$JQ" -sr '.[] | .[] | .filename, (.previous_filename // empty) | select(. != null and . != "")' "$raw")
  rm -f -- "$raw"
  return 0
}

policy_repo() {
  if [ -n "${GITHUB_REPOSITORY:-}" ]; then
    printf '%s\n' "$GITHUB_REPOSITORY"
    return 0
  fi
  local remote url slug
  for remote in "${BASE_REMOTE:-}" upstream origin; do
    [ -n "$remote" ] || continue
    url=$("$GIT" remote get-url "$remote" 2>/dev/null || true)
    slug=$(slug_from_url "$url" 2>/dev/null || true)
    [ -n "$slug" ] || continue
    printf '%s\n' "$slug"
    return 0
  done
  return 1
}

note_dep() {
  if [ "$DRAFT" = true ]; then
    policy_warn "$*"
  else
    policy_error "$*"
  fi
}

# Each comma-separated clause is "#N module/v1.2.3" or "#N contrib".
if [ -n "$depends" ] && [ "$depends_norm" != none ]; then
  load_base_context "${GITHUB_BASE_REF:-${POLICY_BASE:-$(default_branch_name)}}"
  POLICY_REPO=$(policy_repo || true)
  pub_remote=${BASE_REMOTE:-origin}
  clause_text=${depends//,/$'\n'}
  while IFS= read -r clause; do
    clause=$(printf '%s' "$clause" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
    [ -n "$clause" ] || continue
    if ! [[ "$clause" =~ ^#([0-9]+)[[:space:]]+([^[:space:]]+)$ ]]; then
      note_dep "Depends on entry \"${clause}\" must look like #8 binding/v0.4.0 or #10 contrib."
      continue
    fi
    num=${BASH_REMATCH[1]}
    token=${BASH_REMATCH[2]}
    scope=""
    ver=""
    if [ "$token" = contrib ]; then
      scope=contrib
    elif [[ "$token" =~ ^(.+)/v([0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?)$ ]]; then
      scope=${BASH_REMATCH[1]}
      ver=v${BASH_REMATCH[2]}
      if printf '%s\n' "$ver" | grep -Eq -- '-[0-9]{14}-'; then
        note_dep "Depends on #${num} uses ${ver}, which is not a module release tag."
        continue
      fi
    else
      note_dep "Depends on #${num} has invalid scope \"${token}\". Use a module tag or contrib."
      continue
    fi
    dep_line=$(lookup_dep "$num")
    state=${dep_line%%$'\t'*}
    merge=${dep_line#*$'\t'}
    case "$state" in
      MERGED) ;;
      OPEN|DRAFT|CLOSED)
        note_dep "Depends on #${num}, which is ${state}. A closed pull request is not merged."
        continue
        ;;
      *)
        note_dep "Could not verify dependency #${num}. It is not treated as satisfied."
        continue
        ;;
    esac
    if [ -z "$merge" ]; then
      note_dep "Depends on #${num} is merged, but its merge commit is unknown."
      continue
    fi
    if [ -z "${BASE_REMOTE_SHA:-}" ]; then
      note_dep "Could not read the published default branch. #${num} was not accepted."
      continue
    fi
    if ! "$GIT" cat-file -e "${merge}^{commit}" 2>/dev/null; then
      "$GIT" fetch --no-tags "$pub_remote" "$merge" >/dev/null 2>&1 || true
    fi
    if ! "$GIT" merge-base --is-ancestor "$merge" "$BASE_REMOTE_SHA" 2>/dev/null; then
      note_dep "The merge commit of #${num} is not on the published default branch."
      continue
    fi
    dep_changed_scope "$num" "$scope" "$merge"
    scope_code=$?
    if [ "$scope_code" -eq 2 ]; then
      note_dep "Could not read the files in #${num}. Its scope was not accepted."
      continue
    fi
    if [ "$scope_code" -eq 1 ]; then
      note_dep "Depends on #${num} says ${scope}, but the pull request changes ${DEP_BAD_SCOPE}."
      continue
    fi
    [ "$scope" = contrib ] && continue
    if [ "$OFFLINE" -eq 1 ]; then
      note_dep "Depends on ${token} was not checked because tag lookup is offline."
      continue
    fi
    published_tag_contains "$scope" "$merge" "$pub_remote" "$token"
    tag_code=$?
    if [ "$tag_code" -eq 2 ]; then
      note_dep "Could not verify published tag ${token}. It is not treated as released."
      continue
    fi
    if [ "$tag_code" -ne 0 ]; then
      note_dep "Published tag ${token} is not on ${pub_remote}, or it does not contain the merge commit of #${num}."
      continue
    fi
    if [ -n "$primary" ]; then
      required_version "$primary" "$scope"
      req_code=$?
      case "$req_code" in
        0)
          if [ -n "$REQ_VERSION" ] && [ "$REQ_VERSION" != "$ver" ]; then
            note_dep "${primary}/go.mod requires ${scope} ${REQ_VERSION}, not ${ver}."
          fi
          ;;
        1) note_dep "${primary}/go.mod does not require ${scope}." ;;
        3) note_dep "${primary}/go.mod requires ${REQ_VERSION}, which cannot be checked as a release tag." ;;
        *) note_dep "Could not read the required version of ${scope} from ${primary}/go.mod." ;;
      esac
    fi
  done <<<"$clause_text"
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
if [ "$scope_count" -gt 1 ]; then
  policy_error "This pull request changes more than one scope (${scope_list}). Open one pull request per module. A rename that crosses those scopes needs the same split."
elif [ "$scope_count" -eq 1 ] && [ -n "$primary" ] && [ "$primary" != "$only_scope" ]; then
  policy_error "Module is ${primary}, but the changed files belong to ${only_scope}."
elif [ "$scope_count" -eq 1 ] && [ -n "$title_scope" ] && [ "$title_scope" != "$only_scope" ]; then
  policy_error "Title prefix is ${title_scope}, but the changed files belong to ${only_scope}."
fi

gomod_changed=0
if grep -Eq '(^|/)go\.mod$' "$FILES_FILE"; then
  gomod_changed=1
fi
if [ "$gomod_changed" -eq 1 ] && { [ -z "$depends" ] || [ "$depends_norm" = none ]; }; then
  policy_warn "A go.mod file changed and Depends on is None. Confirm the required module versions are already published. A local workspace replace does not prove that."
fi

if [ -n "$primary" ] && [ -n "$title_scope" ] && [ "$title_scope" != "$primary" ]; then
  policy_error "Title prefix (${title_scope}) and module (${primary}) differ."
fi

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
