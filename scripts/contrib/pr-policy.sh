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

lookup_dep() {
  local num="$1"
  if [ -n "${DEP_STATE[$num]:-}" ]; then
    printf '%s\n' "${DEP_STATE[$num]}"
    return 0
  fi
  if [ "$OFFLINE" -eq 1 ]; then
    printf '%s\n' UNKNOWN
    return 0
  fi
  local raw
  if ! raw=$("$GH" pr view "$num" --json state,isDraft --jq 'if .isDraft then "DRAFT" else .state end' 2>/dev/null); then
    printf '%s\n' UNKNOWN
    return 0
  fi
  printf '%s\n' "$raw"
}

if [ -n "$depends" ] && [ "$depends_norm" != none ]; then
  while read -r num; do
    [ -z "$num" ] && continue
    state=$(lookup_dep "$num")
    case "$state" in
      MERGED) ;;
      OPEN|DRAFT|CLOSED)
        if [ "$DRAFT" = true ]; then
          policy_warn "Depends on #${num}, which is ${state}. A closed pull request is not merged. This draft is not merge-ready."
        else
          policy_error "Depends on #${num}, which is ${state}. A closed pull request is not merged. Keep this pull request in draft until the dependency is merged and released."
        fi
        ;;
      *)
        if [ "$DRAFT" = true ]; then
          policy_warn "Could not verify dependency #${num}. It is not treated as satisfied."
        else
          policy_error "Could not verify dependency #${num}. Refusing to treat it as satisfied."
        fi
        ;;
    esac
  done < <(printf '%s\n' "$depends" | grep -Eo '#[0-9]+' | tr -d '#' | sort -u)
  if printf '%s\n' "$depends" | grep -Eq '[A-Za-z0-9_./-]+/v[0-9]'; then
    :
  elif [ "$DRAFT" != true ] && printf '%s\n' "$depends" | grep -Eq 'not released|unverified'; then
    policy_error "Depends on names a module that is not released. Cite the merged pull request and the published module tag, for example #8 binding/v0.4.0."
  fi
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
