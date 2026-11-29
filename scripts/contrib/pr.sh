#!/usr/bin/env bash
# Prepare and open module-scoped pull requests.
# Git state comes from git. GitHub state comes from gh. AI text is optional.
set -uo pipefail

script_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$script_dir/lib.sh"

GH="${GH:-gh}"
STATE_LOCK_HELD=""

STATE_LOCK_DEPTH=0

state_lock() {
  STATE_LOCK_DEPTH=$((STATE_LOCK_DEPTH + 1))
  [ "$STATE_LOCK_DEPTH" -eq 1 ] || return 0
  local dir lock pid i
  dir=$(dirname -- "$(state_file)")
  mkdir -p -- "$dir"
  lock="$dir/pr-state.lockdir"
  i=0
  while ! mkdir -- "$lock" 2>/dev/null; do
    pid=$(cat "$lock/pid" 2>/dev/null || true)
    if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
      rm -rf -- "$lock"
      continue
    fi
    i=$((i + 1))
    [ "$i" -lt 50 ] || die "Timed out waiting for ${lock}. If no other pr command is running, remove that directory and retry."
    sleep 0.1
  done
  printf '%s\n' "$$" >"$lock/pid"
  STATE_LOCK_HELD=$lock
}

state_unlock() {
  local force="${1:-}"
  if [ "$force" != force ] && [ "$STATE_LOCK_DEPTH" -gt 1 ]; then
    STATE_LOCK_DEPTH=$((STATE_LOCK_DEPTH - 1))
    return 0
  fi
  STATE_LOCK_DEPTH=0
  [ -n "${STATE_LOCK_HELD:-}" ] || return 0
  rm -rf -- "$STATE_LOCK_HELD"
  STATE_LOCK_HELD=""
}

die() {
  state_unlock force
  ui_error "$*"
  exit 1
}

need_gum() {
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    return 0
  fi
  if ! ui_gum --version >/dev/null 2>&1; then
    die "gum is required for the interactive prompts. Install gum, or follow the manual workflow in CONTRIBUTING.md."
  fi
}

confirm_default_yes() {
  local prompt="$1"
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    return 0
  fi
  ui_gum confirm "$prompt" </dev/tty
}

confirm_default_no() {
  local prompt="$1"
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    return 1
  fi
  ui_gum confirm "$prompt" </dev/tty
}

prompt_line() {
  local label="$1"
  local value="$2"
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    printf '%s\n' "$value"
    return 0
  fi
  ui_gum input --header "$label" --value "$value" </dev/tty
}

# gum choose takes choices as arguments. Piping them and then reading stdin
# from /dev/tty drops the list, and gum exits with "no options provided".
gum_choose() {
  local mode="$1"
  local header="$2"
  shift 2
  [ "$#" -gt 0 ] || return 1
  local -a flags=(--header "$header")
  if [ "$mode" = many ]; then
    flags=(--no-limit "${flags[@]}")
  fi
  if : </dev/tty 2>/dev/null; then
    ui_gum choose "${flags[@]}" "$@" </dev/tty
  else
    ui_gum choose "${flags[@]}" "$@"
  fi
}

# gum filter is the searchable multi-select. Choices are arguments, same as choose.
gum_filter_many() {
  local header="$1"
  shift
  [ "$#" -gt 0 ] || return 1
  local -a flags=(--no-limit --fuzzy --height 15 --placeholder "Filter..." --header "$header")
  if : </dev/tty 2>/dev/null; then
    ui_gum filter "${flags[@]}" "$@" </dev/tty
  else
    ui_gum filter "${flags[@]}" "$@"
  fi
}

require_gh() {
  if [ ! -x "$GH" ] && ! command -v "$GH" >/dev/null 2>&1; then
    die "The gh command is not available. Install GitHub CLI and run 'gh auth login', or open the pull request in the browser. CONTRIBUTING.md has the manual steps."
  fi
  if ! "$GH" auth status >/dev/null 2>&1; then
    die "gh is not logged in. Run 'gh auth login', then retry. The manual workflow in CONTRIBUTING.md does not need gh."
  fi
}

json_array() {
  if [ "$#" -eq 0 ]; then
    printf '%s\n' '[]'
    return 0
  fi
  "$JQ" -n -c '$ARGS.positional' --args "$@"
}

read_issue() {
  local number="$1"
  if [ "${RIVAAS_OFFLINE:-}" = 1 ]; then
    ISSUE_TITLE=${RIVAAS_ISSUE_TITLE:-"Issue ${number}"}
    ISSUE_STATE=OPEN
    ISSUE_URL=""
    return 0
  fi
  require_gh
  local json repo
  repo=$(github_repo) || die "No GitHub remote is available to read issue #${number}."
  if ! json=$("$GH" issue view "$number" --repo "$repo" --json number,title,state,url); then
    die "Could not read issue #${number}. Check the number and 'gh auth status'."
  fi
  ISSUE_TITLE=$(printf '%s' "$json" | "$JQ" -r '.title')
  ISSUE_STATE=$(printf '%s' "$json" | "$JQ" -r '.state')
  ISSUE_URL=$(printf '%s' "$json" | "$JQ" -r '.url')
}

maybe_fetch() {
  local branch="${1:-}"
  load_base_context "$branch"
  if [ "${RIVAAS_SKIP_FETCH:-}" = 1 ]; then
    BASE_FETCH_STATUS=skipped
    return 0
  fi
  if [ -z "$BASE_REMOTE" ]; then
    BASE_FETCH_STATUS=no-remote
    ui_warn "No remote tracks ${BASE_BRANCH}. Using local history only."
    return 0
  fi
  local err ref_label
  ref_label="${BASE_REMOTE}/${BASE_BRANCH}"
  err=$(mktemp)
  if "$GIT" fetch "$BASE_REMOTE" --prune >"$err" 2>&1; then
    BASE_FETCH_STATUS=ok
    rm -f -- "$err"
    if [ -n "$BASE_REF" ] && "$GIT" show-ref --verify --quiet "$BASE_REF"; then
      BASE_REMOTE_SHA=$("$GIT" rev-parse "$BASE_REF")
    fi
    return 0
  fi
  BASE_FETCH_STATUS=failed
  BASE_FETCH_ERROR=$(cat "$err" 2>/dev/null || true)
  rm -f -- "$err"
  ui_error "Failed to fetch ${ref_label}."
  echo "" >&2
  ui_info "Git error:"
  if [ -n "$BASE_FETCH_ERROR" ]; then
    printf '%s\n' "$BASE_FETCH_ERROR" >&2
  else
    ui_info "(git produced no output)"
  fi
  echo "" >&2
  ui_info "Remote ${BASE_BRANCH} could not be verified."
  ui_info "Commit references can use local history after you confirm."
  ui_info "Preparing a new pull request branch is blocked until a safe base is available."
  if [ -n "$BASE_REMOTE_SHA" ]; then
    local ahead
    ahead=$("$GIT" rev-list --count "${BASE_REMOTE_SHA}..${BASE_LOCAL_SHA}" 2>/dev/null || printf '?')
    ui_info "Last known ${BASE_REF} is ${BASE_REMOTE_SHA:0:7}. Local ${BASE_BRANCH} is ${ahead} commit(s) ahead of it."
  else
    ui_info "No remote-tracking ref ${BASE_REF:-${ref_label}} is available."
  fi
  ui_info "Retry with: git fetch ${BASE_REMOTE}"
}

warn_if_linked_worktree() {
  local git_dir common
  git_dir=$(cd "$("$GIT" rev-parse --git-dir)" && pwd)
  common=$(cd "$("$GIT" rev-parse --git-common-dir)" && pwd)
  if [ "$git_dir" != "$common" ]; then
    ui_warn "This directory is a linked worktree. Only changes in this worktree are visible."
  fi
}

modules_with_changes() {
  local unit staged unstaged untracked total
  while IFS= read -r unit; do
    [ -z "$unit" ] && continue
    read -r staged unstaged untracked <<<"$(count_changes "$unit")"
    total=$((staged + unstaged + untracked))
    if [ "$total" -gt 0 ]; then
      printf '%s\n' "$unit"
    fi
  done < <(find_modules)
}

show_change_table() {
  local unit staged unstaged untracked
  printf 'Module\tStaged\tModified\tUntracked\n'
  while IFS= read -r unit; do
    [ -z "$unit" ] && continue
    read -r staged unstaged untracked <<<"$(count_changes "$unit")"
    printf '%s\t%s\t%s\t%s\n' "$unit" "$staged" "$unstaged" "$untracked"
  done
}

pick_modules() {
  local available="$1"
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    local want="${RIVAAS_MODULES:-}"
    [ -n "$want" ] || die "Set RIVAAS_MODULES to the modules to prepare."
    local unit
    for unit in $want; do
      if ! printf '%s\n' "$available" | grep -Fxq "$unit"; then
        die "Module ${unit} is not an available change or an existing plan."
      fi
      printf '%s\n' "$unit"
    done
    return 0
  fi
  ui_info "Modules you can prepare:"
  echo "" >&2
  {
    show_change_table <<<"$available" | ui_gum table --print --separator "$(printf '\t')"
  } >&2 || show_change_table <<<"$available" >&2
  echo "" >&2
  ui_info "Space selects a module. Enter confirms. Each module becomes its own branch and pull request."
  local -a options=()
  local unit
  mapfile -t options <<<"$available"
  local -a choices=()
  for unit in "${options[@]}"; do
    [ -n "$unit" ] || continue
    choices+=("$unit")
  done
  local picked
  picked=$(gum_choose many "Select modules for this issue:" "${choices[@]}") || return 1
  [ -n "$picked" ] || return 1
  printf '%s\n' "$picked"
}

# Change-level edges. A declared go.mod requirement is only a hint.
ask_change_deps() {
  local selected="$1"
  local count
  count=$(printf '%s\n' "$selected" | grep -c . || true)
  [ "$count" -gt 1 ] || return 0
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    local raw="${RIVAAS_DEPS:-}"
    local edge
    IFS=',' read -r -a edges <<<"$raw"
    for edge in "${edges[@]+"${edges[@]}"}"; do
      [ -z "$edge" ] && continue
      local dep=${edge%%:*}
      local on=${edge#*:}
      [ -n "$dep" ] && [ -n "$on" ] && [ "$dep" != "$on" ] || continue
      printf '%s\t%s\n' "$dep" "$on"
    done
    return 0
  fi
  echo "" >&2
  ui_info "Declared Go requirements among the selection (not the same as a change-level dependency):"
  local unit deps
  local any=0
  while IFS= read -r unit; do
    [ -z "$unit" ] && continue
    deps=$(declared_dep_dirs "$unit" | while IFS= read -r dep; do
      [ -z "$dep" ] && continue
      printf '%s\n' "$selected" | grep -Fxq "$dep" && printf '%s\n' "$dep"
    done || true)
    if [ -n "$deps" ]; then
      any=1
      while IFS= read -r dep; do
        [ -z "$dep" ] && continue
        printf '  %s requires %s\n' "$unit" "$dep" >&2
      done <<<"$deps"
    fi
  done <<<"$selected"
  [ "$any" -eq 1 ] || ui_info "  None."
  echo "" >&2
  ui_info "Select changes that need new, unpublished functionality from another selected module."
  local -a options=()
  local a b
  while IFS= read -r a; do
    [ -z "$a" ] && continue
    while IFS= read -r b; do
      [ -z "$b" ] && continue
      [ "$a" = "$b" ] && continue
      options+=("$a -> $b")
    done <<<"$selected"
  done <<<"$selected"
  [ "${#options[@]}" -gt 0 ] || return 0
  local picked
  picked=$(gum_choose many "Change-level dependencies:" "${options[@]}") || return 1
  while IFS= read -r edge; do
    [ -z "$edge" ] && continue
    printf '%s\t%s\n' "${edge%% -> *}" "${edge##* -> }"
  done <<<"$picked"
}

# module/12-short-description. Nested module paths stay intact.
# The description slug does not repeat the module name.
suggest_branch() {
  local unit="$1"
  local number="$2"
  local description="$3"
  local slug unit_slug
  slug=$(slugify "$description")
  unit_slug=$(slugify "$(printf '%s' "$unit" | tr '/' '-')")
  if [ -n "$unit_slug" ] && [ "$slug" = "$unit_slug" ]; then
    slug=""
  elif [ -n "$unit_slug" ] && [[ "$slug" == "$unit_slug-"* ]]; then
    slug=${slug#"$unit_slug-"}
  fi
  [ -n "$slug" ] || slug=change
  printf '%s/%s-%s\n' "$unit" "$number" "$slug"
}

branch_for_unit() {
  local unit="$1"
  local number="$2"
  local description="$3"
  local key var generated
  generated=$(suggest_branch "$unit" "$number" "$description")
  key=$(printf '%s' "$unit" | tr '/' '_')
  var="RIVAAS_BRANCH_${key}"
  if [[ "$var" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] && [ -n "${!var:-}" ]; then
    printf '%s\n' "${!var}"
    return 0
  fi
  if [ -n "${RIVAAS_BRANCH:-}" ] && [ "${PLAN_COUNT:-1}" = 1 ]; then
    printf '%s\n' "$RIVAAS_BRANCH"
    return 0
  fi
  prompt_line "Branch for ${unit}" "$generated"
}

valid_branch() {
  local branch="$1"
  [ -n "$branch" ] || return 1
  "$GIT" check-ref-format --branch "$branch" >/dev/null 2>&1
}

branch_exists() {
  local branch="$1"
  local remote
  "$GIT" show-ref --verify --quiet "refs/heads/${branch}" && return 0
  while IFS= read -r remote; do
    [ -n "$remote" ] || continue
    "$GIT" show-ref --verify --quiet "refs/remotes/${remote}/${branch}" && return 0
  done < <("$GIT" remote)
  return 1
}

worktree_for_branch() {
  local branch="$1"
  local path="" line
  while IFS= read -r line; do
    case "$line" in
      worktree\ *) path=${line#worktree } ;;
      branch\ *)
        if [ "${line#branch }" = "refs/heads/${branch}" ]; then
          printf '%s\n' "$path"
          return 0
        fi
        ;;
    esac
  done < <("$GIT" worktree list --porcelain)
  return 1
}

ensure_worktree() {
  local branch="$1"
  local base_sha="$2"
  local dest actual
  if dest=$(worktree_for_branch "$branch"); then
    actual=$("$GIT" -C "$dest" rev-parse --abbrev-ref HEAD 2>/dev/null || true)
    [ "$actual" = "$branch" ] || die "Worktree ${dest} is ${actual}, not ${branch}. It was not reused."
    WORKTREE_DEST=$dest
    return 0
  fi
  dest=$(worktree_path_for_branch "$branch")
  case "$dest" in
    "$PWD"|"$PWD"/*)
      die "Refusing to create a worktree inside the current working tree (${dest})."
      ;;
  esac
  if [ -e "$dest" ]; then
    die "Path ${dest} already exists and is not a worktree for ${branch}. It was not overwritten."
  fi
  mkdir -p -- "$(dirname -- "$dest")"
  if "$GIT" show-ref --verify --quiet "refs/heads/${branch}"; then
    "$GIT" worktree add "$dest" "$branch" >&2 || die "Could not add a worktree for ${branch}."
  else
    "$GIT" worktree add -b "$branch" "$dest" "$base_sha" >&2 || die "Could not create branch ${branch}."
  fi
  WORKTREE_DEST=$dest
}

worktree_commit_count() {
  local dest="$1"
  local base_sha="$2"
  "$GIT" -C "$dest" rev-list --count "${base_sha}..HEAD"
}

# Historical references used to be stored as plans with landed_commit set.
# Move those into .references so they cannot replace a prepared module plan.
state_normalize='
def canon:
  if type == "string" and ($aux[.] != null) and ($aux[.] != "") then $aux[.] else . end;
def normalize_issue:
  .references = (
    (((.references // [])
      + [(.plans // [])[]
        | select((.landed_commit // null) != null
            and ((.worktree // "") == "")
            and ((.pr_number // null) == null))
        | {
            sha: .landed_commit,
            subject: "",
            abbrev: (.landed_commit[0:7]),
            status: "unverified",
            committed_at: (.prepared_at // ""),
            added_at: (.prepared_at // "")
          }])
    | reverse | unique_by(.sha) | reverse
    | sort_by([.committed_at, .sha]) | reverse)
  )
  | .plans = [
      (.plans // [])[]
      | select(((.landed_commit // null) == null)
          or ((.worktree // "") != "")
          or ((.pr_number // null) != null))
    ]
  | .plans as $orig
  | .plans = (
      $orig
      | map(
          . as $p
          | .modules = ([(.modules // [])[] | canon] | unique)
          | .depends_on = ([(.depends_on // [])[] | canon] | unique)
          | (if ($aux[$p.id] != null) then $aux[$p.id] else $p.id end) as $newid
          | ([$orig[].id | if ($aux[.] != null) then $aux[.] else . end] | map(select(. == $newid)) | length) as $hits
          | if ($newid != $p.id and $hits == 1) then .id = $newid else . end
        )
    );
'

write_state() {
  local filter="${*: -1}"
  local -a args=()
  if [ "$#" -gt 1 ]; then
    args=("${@:1:$#-1}")
  fi
  state_lock
  local file tmp aux
  file=$(ensure_state_file)
  tmp=$(mktemp "$(dirname -- "$file")/pr-state.XXXXXX")
  aux=$(auxiliary_parent_json)
  if ! "$JQ" --argjson aux "$aux" "${args[@]+"${args[@]}"}" "$filter" "$file" >"$tmp"; then
    rm -f -- "$tmp"
    state_unlock
    return 1
  fi
  mv -- "$tmp" "$file"
  state_unlock
}

upsert_issue() {
  local issue="$1"
  local title="$2"
  local base="$3"
  write_state \
    --arg issue "$issue" --arg title "$title" --arg base "$base" \
    "${state_normalize}
    .issues[\$issue] = (.issues[\$issue] // {issue: (\$issue | tonumber), title: \$title, base: \$base, plans: [], references: []})
    | .issues[\$issue].title = \$title
    | .issues[\$issue].base = \$base
    | .issues[\$issue].references //= []
    | .issues[\$issue] |= normalize_issue" \
    || die "Could not update local pull request state."
}

upsert_plan() {
  local issue="$1"
  local plan="$2"
  local id
  id=$(printf '%s' "$plan" | "$JQ" -r '.id')
  # Keep recorded branch, worktree, sub-issue, and pull request fields when
  # the incoming plan leaves them empty. A grouped legacy plan is not shrunk.
  write_state \
    --arg issue "$issue" --arg id "$id" --argjson plan "$plan" \
    "${state_normalize}
    def keep(\$cur; \$next):
      if \$next == null or \$next == \"\" then \$cur else \$next end;
    def same_id(\$cur; \$next):
      if \$next == null or \$next == \"\" then \$cur
      elif \$cur == null or \$cur == \"\" then \$next
      elif (\$cur | tostring) == (\$next | tostring) then \$next
      else error(\"refusing to replace \" + (\$cur | tostring) + \" with \" + (\$next | tostring))
      end;
    .issues[\$issue].plans = (
      (.issues[\$issue].plans // []) as \$plans
      | if any(\$plans[]; .id == \$id) then
          [ \$plans[] | if .id == \$id then
              . as \$old
              | .modules = (if ((\$old.modules // []) | length) > 1 and ((\$plan.modules // []) | length) < ((\$old.modules // []) | length) then \$old.modules else keep(\$old.modules; \$plan.modules) end)
              | .branch = same_id(\$old.branch; \$plan.branch)
              | .worktree = keep(\$old.worktree; \$plan.worktree)
              | .depends_on = (if (\$plan | has(\"depends_on\")) then \$plan.depends_on else (\$old.depends_on // []) end)
              | .description = keep(\$old.description; \$plan.description)
              | .sub_issue = same_id(\$old.sub_issue; \$plan.sub_issue)
              | .sub_issue_url = keep(\$old.sub_issue_url; \$plan.sub_issue_url)
              | .sub_linked = (if (\$plan | has(\"sub_linked\")) and (\$plan.sub_linked != null) then \$plan.sub_linked else (\$old.sub_linked // false) end)
              | .sub_pending = (if (\$plan | has(\"sub_pending\")) then \$plan.sub_pending else (\$old.sub_pending // false) end)
              | .pr_number = same_id(\$old.pr_number; \$plan.pr_number)
              | .pr_url = keep(\$old.pr_url; \$plan.pr_url)
              | .adopted = ((\$old.adopted // false) or (\$plan.adopted // false))
              | .justification = keep(\$old.justification; \$plan.justification)
              | .prepared_at = (\$old.prepared_at // \$plan.prepared_at)
            else . end ]
        else
          \$plans + [\$plan]
        end
    )
    | .issues[\$issue].references //= []
    | .issues[\$issue] |= normalize_issue" \
    || die "Could not update local pull request state."
}

# Change only the named fields on an existing plan.
patch_plan() {
  local issue="$1"
  local id="$2"
  local expr="$3"
  shift 3
  local filter
  filter="${state_normalize}"$'\n.issues[$issue].plans |= map(if .id == $id then ('"$expr"$') else . end) | .issues[$issue] |= normalize_issue'
  write_state --arg issue "$issue" --arg id "$id" "$@" "$filter" \
    || die "Could not update local pull request state."
}

get_plan() {
  local issue="$1"
  local id="$2"
  local file
  file=$(state_file)
  [ -f "$file" ] || return 1
  "$JQ" -e --arg issue "$issue" --arg id "$id" \
    '.issues[$issue].plans[] | select(.id == $id)' "$file"
}

make_plan_json() {
  local id="$1"
  local modules_json="$2"
  local branch="$3"
  local worktree="$4"
  local depends_json="$5"
  local description="$6"
  local adopted="$7"
  local landed="${8:-}"
  "$JQ" -n \
    --arg id "$id" \
    --argjson modules "$modules_json" \
    --arg branch "$branch" \
    --arg worktree "$worktree" \
    --argjson depends_on "$depends_json" \
    --arg description "$description" \
    --argjson adopted "$adopted" \
    --arg landed "$landed" \
    '{
      id: $id,
      modules: $modules,
      branch: $branch,
      worktree: $worktree,
      depends_on: $depends_on,
      description: $description,
      justification: "",
      pr_number: null,
      pr_url: null,
      adopted: $adopted,
      landed_commit: (if $landed == "" then null else $landed end),
      prepared_at: (now | todate)
    }'
}

# 0 ready, 1 blocked, 2 unverified. A closed unmerged pull request is blocked.
# A Go module also needs a published tag. contrib only needs the merge on the remote base.
plan_dependency_ready() {
  local issue="$1"
  local dep="$2"
  TAG_READY_NAME=""
  DEP_READY_SHA=""
  local override=",${RIVAAS_DEP_STATE:-},"
  case "$override" in
    *",${dep}=ready,"*) return 0 ;;
    *",${dep}=blocked,"*) return 1 ;;
    *",${dep}=unverified,"*) return 2 ;;
  esac
  local plan pr landed sha state merge_sha code
  plan=$(get_plan "$issue" "$dep" 2>/dev/null) || return 1
  landed=$(printf '%s' "$plan" | "$JQ" -r '.landed_commit // empty')
  pr=$(printf '%s' "$plan" | "$JQ" -r '.pr_number // empty')
  sha=""
  if [ -n "$landed" ]; then
    sha=$landed
  elif [ -n "$pr" ] && [ "${RIVAAS_OFFLINE:-}" != 1 ]; then
    local -a repo_flag=()
    local repo_name=""
    if repo_name=$(github_repo); then
      repo_flag=(--repo "$repo_name")
    fi
    if ! state=$("$GH" pr view "$pr" "${repo_flag[@]}" --json state,mergeCommit --jq '[.state, (.mergeCommit.oid // "")] | join(" ")' 2>/dev/null); then
      return 2
    fi
    merge_sha=${state#* }
    state=${state%% *}
    [ "$state" = MERGED ] || return 1
    sha=$merge_sha
  else
    return 1
  fi
  [ -n "$sha" ] || return 1
  if ! "$GIT" cat-file -e "${sha}^{commit}" 2>/dev/null; then
    return 2
  fi
  if [ -z "${BASE_REMOTE_SHA:-}" ]; then
    return 2
  fi
  "$GIT" merge-base --is-ancestor "$sha" "$BASE_REMOTE_SHA" 2>/dev/null || return 1
  DEP_READY_SHA=$sha
  if [ ! -f "${dep}/go.mod" ]; then
    return 0
  fi
  published_tag_contains "$dep" "$sha"
  code=$?
  return "$code"
}

# Print "#N contrib" or "#N module/vX.Y.Z" from the consumer go.mod.
# Return 1 when that dependency is not verified. The text has no status word.
dependency_ref() {
  local issue="$1"
  local dep="$2"
  local primary="$3"
  local plan pr sha token req_code tag_code
  plan=$(get_plan "$issue" "$dep" 2>/dev/null || true)
  pr=""
  [ -n "$plan" ] && pr=$(printf '%s' "$plan" | "$JQ" -r '.pr_number // empty')
  if [ -z "$pr" ]; then
    ui_warn "Dependency ${dep} has no pull request number, so it was left out of Depends on."
    return 1
  fi
  plan_dependency_ready "$issue" "$dep" || true
  sha=${DEP_READY_SHA:-}
  if [ "$dep" = contrib ]; then
    printf '#%s contrib\n' "$pr"
    [ -n "$sha" ] && return 0
    ui_warn "Dependency #${pr} (contrib) is not merged on the published default branch. The pull request stays a draft until it is."
    return 1
  fi
  required_version "$primary" "$dep"
  req_code=$?
  if [ "$req_code" -ne 0 ] || [ -z "${REQ_VERSION:-}" ]; then
    case "$req_code" in
      1) ui_warn "${primary}/go.mod does not require ${dep}. Add it, then set Depends on to #${pr} ${dep}/<version> before marking the draft ready." ;;
      3) ui_warn "${primary}/go.mod requires ${REQ_VERSION}, which is not a release tag. #${pr} was left out of Depends on." ;;
      *) ui_warn "Could not read the required version of ${dep} from ${primary}/go.mod. #${pr} was left out of Depends on." ;;
    esac
    return 1
  fi
  token="${dep}/${REQ_VERSION}"
  printf '#%s %s\n' "$pr" "$token"
  if [ -z "$sha" ]; then
    ui_warn "Dependency #${pr} is not merged on the published default branch. Keep this pull request a draft until ${token} is published."
    return 1
  fi
  published_tag_contains "$dep" "$sha" "${BASE_REMOTE:-}" "$token"
  tag_code=$?
  [ "$tag_code" -eq 0 ] && return 0
  if [ "$tag_code" -eq 2 ]; then
    ui_warn "Could not verify published tag ${token}. #${pr} is not treated as released."
  else
    ui_warn "Published tag ${token} is missing, or it does not contain the merge of #${pr}."
  fi
  return 1
}

prepare_one_plan() {
  local issue="$1"
  local base_sha="$2"
  local id="$3"
  local branch="$4"
  shift 4
  local -a units=("$@")
  local dest count
  if ! selection_is_safe "${units[@]}"; then
    die "Cannot isolate ${id}. A rename or copy crosses a module boundary that is not part of this pull request."
  fi
  ensure_worktree "$branch" "$base_sha"
  dest=$WORKTREE_DEST
  count=$(worktree_commit_count "$dest" "$base_sha")
  if [ "$count" -gt 0 ]; then
    ui_info "Branch ${branch} already has ${count} commit(s). Adopting it without copying."
    PREPARED_WORKTREE=$dest
    return 0
  fi
  if [ -n "$("$GIT" -C "$dest" status --porcelain)" ]; then
    ui_info "Worktree ${dest} already has uncommitted changes. Leaving it as it is."
    ui_info "New edits for ${id} are still in the original checkout. They were not copied."
    PREPARED_WORKTREE=$dest
    return 0
  fi
  isolate_units "$dest" "${units[@]}" || die "Could not copy ${id} into ${dest}. The original working tree was not modified."
  PREPARED_WORKTREE=$dest
}

active_plan_ids() {
  local issue="$1"
  local file
  file=$(state_file)
  [ -f "$file" ] || return 0
  "$JQ" -r --arg issue "$issue" '
    .issues[$issue].plans[]?
    | select(((.modules // []) | length) <= 1)
    | .id
  ' "$file"
}

note_legacy_groups() {
  local issue="$1"
  local file plan id mods n
  file=$(state_file)
  [ -f "$file" ] || return 0
  while IFS= read -r plan; do
    [ -n "$plan" ] || continue
    id=$(printf '%s' "$plan" | "$JQ" -r '.id')
    mods=$(printf '%s' "$plan" | "$JQ" -r '(.modules // []) | join(", ")')
    n=$(printf '%s' "$plan" | "$JQ" '(.modules // []) | length')
    [ "$n" -gt 1 ] || continue
    ui_warn "Plan ${id} still records several modules: ${mods}."
    ui_info "Grouped pull requests are no longer created. This record was left in place."
    ui_info "Finish that branch yourself, then prepare each remaining module on its own branch."
  done < <("$JQ" -c --arg issue "$issue" '.issues[$issue].plans[]? | select(((.modules // []) | length) > 1)' "$file")
}

describe_fallback() {
  local unit="$1"
  local title="$2"
  local rest=update
  if [[ "$title" == "$unit:"* ]]; then
    rest=${title#"$unit:"}
    rest=${rest#" "}
  fi
  [ -n "$rest" ] || rest=update
  printf '%s\n' "$rest"
}

scope_description() {
  local unit="$1"
  local fallback="$2"
  local key value
  key="RIVAAS_DESC_$(printf '%s' "$unit" | tr '/' '_')"
  if [[ "$key" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] && [ -n "${!key:-}" ]; then
    printf '%s\n' "${!key}"
    return 0
  fi
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    printf '%s\n' "$fallback"
    return 0
  fi
  value=$(prompt_line "Short description for ${unit}" "$fallback")
  [ -n "$value" ] || value=$fallback
  printf '%s\n' "$value"
}

require_issue_hierarchy() {
  require_gh
  "$GH" issue create --help 2>&1 | grep -q -- '--parent' || die "This workflow needs gh 2.94.0 or newer for sub-issues. Upgrade gh, or follow the manual steps in CONTRIBUTING.md."
}

remote_for_slug() {
  local want="$1"
  local remote url slug
  while IFS= read -r remote; do
    [ -n "$remote" ] || continue
    url=$("$GIT" remote get-url "$remote" 2>/dev/null || true)
    slug=$(slug_from_url "$url" 2>/dev/null || true)
    [ "$slug" = "$want" ] || continue
    printf '%s\n' "$remote"
    return 0
  done < <("$GIT" remote)
  return 1
}

# GH_REPO is the upstream GitHub repository. PUSH_REMOTE is where this checkout pushes.
# A fork sets PUSH_FORK_OWNER so the pull request head is owner:branch.
resolve_github() {
  [ -n "${GH_REPO:-}" ] && [ -n "${PUSH_REMOTE:-}" ] && return 0
  local json fork parent
  if json=$("$GH" repo view --json nameWithOwner,parent 2>/dev/null); then
    fork=$(printf '%s' "$json" | "$JQ" -r '.nameWithOwner // empty')
    parent=$(printf '%s' "$json" | "$JQ" -r '.parent.nameWithOwner // empty')
    if [ -n "$parent" ]; then
      GH_REPO=$parent
      PUSH_FORK_OWNER=${fork%%/*}
      PUSH_REMOTE=$(remote_for_slug "$fork") || die "No git remote matches the fork ${fork}."
    elif [ -n "$fork" ]; then
      GH_REPO=$fork
      PUSH_FORK_OWNER=""
      PUSH_REMOTE=$(remote_for_slug "$fork") || die "No git remote matches ${fork}."
    fi
  fi
  if [ -z "${GH_REPO:-}" ]; then
    local remote url
    for remote in "${BASE_REMOTE:-}" origin; do
      [ -n "$remote" ] || continue
      url=$("$GIT" remote get-url "$remote" 2>/dev/null || true)
      GH_REPO=$(slug_from_url "$url" 2>/dev/null || true)
      [ -n "$GH_REPO" ] || continue
      PUSH_REMOTE=$remote
      PUSH_FORK_OWNER=""
      break
    done
  fi
  [ -n "${GH_REPO:-}" ] && [ -n "${PUSH_REMOTE:-}" ]
}

github_repo() {
  resolve_github || return 1
  printf '%s\n' "$GH_REPO"
}

pr_head_ref() {
  local branch="$1"
  resolve_github || return 1
  if [ -n "${PUSH_FORK_OWNER:-}" ]; then
    printf '%s:%s\n' "$PUSH_FORK_OWNER" "$branch"
  else
    printf '%s\n' "$branch"
  fi
}

# One compact JSON object per sub-issue. A failed lookup is an error, not an empty list.
list_subissues() {
  local parent="$1"
  local repo="$2"
  local raw status
  raw=$(mktemp)
  if ! "$GH" api --paginate "repos/${repo}/issues/${parent}/sub_issues" >"$raw"; then
    rm -f -- "$raw"
    return 1
  fi
  "$JQ" -sc '.[] | .[] | {number, title, url: .html_url, body}' "$raw"
  status=$?
  rm -f -- "$raw"
  return "$status"
}

mapped_subissue() {
  local unit="$1"
  local pair
  local -a pairs=()
  IFS=',' read -r -a pairs <<<"${RIVAAS_SUBISSUE_MAP:-}"
  for pair in "${pairs[@]+"${pairs[@]}"}"; do
    [ "${pair%%=*}" = "$unit" ] || continue
    printf '%s\n' "${pair#*=}"
    return 0
  done
  return 1
}

scope_marker() {
  printf 'rivaas-scope: %s\n' "$1"
}

# Confirm the child is parented to this issue. Do not reparent a different issue.
confirm_subissue_link() {
  local parent="$1"
  local number="$2"
  local repo="$3"
  local got
  got=$("$GH" issue view "$number" --repo "$repo" --json parent --jq '.parent.number // empty' 2>/dev/null) || return 1
  if [ "$got" = "$parent" ]; then
    return 0
  fi
  if [ -n "$got" ]; then
    ui_warn "Issue #${number} already belongs to #${got}. It was not moved under #${parent}."
    return 1
  fi
  "$GH" issue edit "$parent" --repo "$repo" --add-sub-issue "$number" >/dev/null || return 1
  got=$("$GH" issue view "$number" --repo "$repo" --json parent --jq '.parent.number // empty' 2>/dev/null) || return 1
  [ "$got" = "$parent" ]
}

record_subissue() {
  local issue="$1"
  local id="$2"
  local expr='.sub_issue_url = $url | .sub_linked = $linked | .sub_pending = $pending'
  local -a args=(--arg url "${SUB_URL:-}" --argjson linked "${SUB_LINKED:-false}" --argjson pending "${SUB_PENDING:-false}")
  if [ -n "${SUB_NUMBER:-}" ]; then
    expr="${expr} | .sub_issue = (if .sub_issue == null or .sub_issue == \"\" or (.sub_issue | tostring) == (\$num | tostring) then \$num else error(\"refusing to replace sub-issue \" + (.sub_issue | tostring) + \" with \" + (\$num | tostring)) end)"
    args+=(--argjson num "$SUB_NUMBER")
  fi
  patch_plan "$issue" "$id" "$expr" "${args[@]}"
}

# 0 recorded, 1 not found, 2 wrong scope, 3 another parent.
bind_subissue() {
  local parent="$1"
  local unit="$2"
  local repo="$3"
  local number="$4"
  local issue="$5"
  local json title body url parent_num
  json=$("$GH" issue view "$number" --repo "$repo" --json title,body,url,parent 2>/dev/null) || return 1
  title=$(printf '%s' "$json" | "$JQ" -r '.title')
  body=$(printf '%s' "$json" | "$JQ" -r '.body // ""')
  url=$(printf '%s' "$json" | "$JQ" -r '.url')
  parent_num=$(printf '%s' "$json" | "$JQ" -r '.parent.number // empty')
  if ! printf '%s\n' "$body" | grep -Fxq "$(scope_marker "$unit")" && [[ "$title" != "$unit: "* ]]; then
    return 2
  fi
  if [ -n "$parent_num" ] && [ "$parent_num" != "$parent" ]; then
    return 3
  fi
  SUB_NUMBER=$number
  SUB_URL=$url
  SUB_PENDING=false
  SUB_LINKED=false
  if [ "$parent_num" = "$parent" ] || confirm_subissue_link "$parent" "$number" "$repo"; then
    SUB_LINKED=true
  else
    ui_warn "Issue #${number} for ${unit} is saved. Linking it under #${parent} failed. Another issue was not created."
  fi
  record_subissue "$issue" "$unit"
  return 0
}

ensure_subissue() {
  local parent="$1"
  local unit="$2"
  local description="$3"
  local issue="$4"
  local existing="" pending=false
  SUB_NUMBER=""
  SUB_URL=""
  SUB_LINKED=false
  SUB_PENDING=false
  state_lock
  require_issue_hierarchy
  local repo mapped status fresh
  repo=$(github_repo) || die "No GitHub remote is available for sub-issues."
  fresh=$(get_plan "$issue" "$unit" 2>/dev/null || true)
  if [ -n "$fresh" ]; then
    existing=$(printf '%s' "$fresh" | "$JQ" -r '.sub_issue // empty')
    pending=$(printf '%s' "$fresh" | "$JQ" -r '.sub_pending // false')
  fi
  if mapped=$(mapped_subissue "$unit"); then
    if [ -n "$existing" ] && [ "$existing" != null ] && [ "$existing" != "$mapped" ]; then
      state_unlock
      die "Module ${unit} already uses sub-issue #${existing}. Refusing to replace it with #${mapped}."
    fi
    bind_subissue "$parent" "$unit" "$repo" "$mapped" "$issue"
    status=$?
    state_unlock
    case "$status" in
      0) return 0 ;;
      2) die "Issue #${mapped} is not the ${unit} sub-issue. Nothing was created." ;;
      3) die "Issue #${mapped} belongs to another parent. It was not moved." ;;
      *) die "Issue #${mapped} was not found in ${repo}. Nothing was created." ;;
    esac
  fi
  if [ -n "$existing" ] && [ "$existing" != null ]; then
    if bind_subissue "$parent" "$unit" "$repo" "$existing" "$issue"; then
      state_unlock
      return 0
    fi
    SUB_NUMBER=$existing
    SUB_PENDING=false
    SUB_LINKED=false
    record_subissue "$issue" "$unit"
    state_unlock
    ui_warn "Sub-issue #${existing} for ${unit} is recorded. It could not be confirmed under #${parent}. A new issue was not created."
    return 0
  fi
  if [ "$pending" = true ]; then
    die "A previous sub-issue create for ${unit} did not record a number. It was not retried. Set RIVAAS_SUBISSUE_MAP=${unit}=<number> if the issue exists."
  fi
  local -a strong=() weak=()
  local row num title url body rest list
  list=$(mktemp)
  if ! list_subissues "$parent" "$repo" >"$list"; then
    rm -f -- "$list"
    die "Could not list sub-issues of #${parent}. No new issue was created."
  fi
  while IFS= read -r row; do
    [ -n "$row" ] || continue
    num=$(printf '%s' "$row" | "$JQ" -r '.number')
    title=$(printf '%s' "$row" | "$JQ" -r '.title')
    url=$(printf '%s' "$row" | "$JQ" -r '.url')
    body=$(printf '%s' "$row" | "$JQ" -r '.body // ""')
    if printf '%s\n' "$body" | grep -Fxq "$(scope_marker "$unit")"; then
      strong+=("${num}	${url}")
    elif [[ "$title" == "$unit: "* ]]; then
      weak+=("${num}	${url}")
    fi
  done <"$list"
  rm -f -- "$list"
  local -a matches=()
  if [ "${#strong[@]}" -gt 0 ]; then
    matches=("${strong[@]}")
  elif [ "${#weak[@]}" -gt 0 ]; then
    matches=("${weak[@]}")
  fi
  if [ "${#matches[@]}" -gt 1 ]; then
    if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
      die "Several sub-issues match ${unit}. Set RIVAAS_SUBISSUE_MAP=${unit}=<number>. No new issue was created."
    fi
    local choice
    choice=$(gum_choose one "Which existing sub-issue is ${unit}?" "${matches[@]}") || die "No sub-issue selected. Nothing new was created."
    matches=("$choice")
  fi
  if [ "${#matches[@]}" -eq 1 ]; then
    SUB_NUMBER=${matches[0]%%$'\t'*}
    SUB_URL=${matches[0]#*$'\t'}
    SUB_LINKED=true
    SUB_PENDING=false
    record_subissue "$issue" "$unit"
    ui_info "Reusing sub-issue #${SUB_NUMBER} for ${unit}."
    state_unlock
    return 0
  fi
  SUB_PENDING=true
  record_subissue "$issue" "$unit"
  local created body_file
  body_file=$(mktemp)
  printf '%s\n\nPart of #%s.\n' "$(scope_marker "$unit")" "$parent" >"$body_file"
  if ! created=$("$GH" issue create --repo "$repo" --title "${unit}: ${description}" --body-file "$body_file" --parent "$parent"); then
    rm -f -- "$body_file"
    if [[ "$created" == http* ]]; then
      SUB_URL=$created
      SUB_NUMBER=${created##*/}
      SUB_PENDING=false
      record_subissue "$issue" "$unit"
      ui_warn "Issue #${SUB_NUMBER} was created for ${unit}, but gh reported a later failure. It is saved."
      state_unlock
      return 0
    fi
    die "Creating a sub-issue for ${unit} failed and no issue URL was returned. It was not retried."
  fi
  rm -f -- "$body_file"
  SUB_URL=$created
  SUB_NUMBER=${created##*/}
  [[ "$SUB_NUMBER" =~ ^[0-9]+$ ]] || die "Could not parse the new issue number from ${created}. It was not retried."
  SUB_PENDING=false
  if confirm_subissue_link "$parent" "$SUB_NUMBER" "$repo"; then
    SUB_LINKED=true
  else
    ui_warn "Issue #${SUB_NUMBER} was created for ${unit}. Linking it under #${parent} is not confirmed. Retry prepare."
  fi
  record_subissue "$issue" "$unit"
  state_unlock
}

prepare_new() {
  local issue="$1"
  local base="$2"
  local base_sha="$3"
  local available selected
  require_pr_base
  base_sha=$PR_BASE_SHA
  if [ -n "$BASE_LOCAL_SHA" ] && [ "$BASE_LOCAL_SHA" != "$base_sha" ]; then
    ui_info "Local ${BASE_BRANCH} has commits that are not in the new branch base ${base_sha:0:7}. Those commits stay on local ${BASE_BRANCH}."
  fi
  available=$(modules_with_changes)
  local planned_ids
  planned_ids=$(active_plan_ids "$issue" || true)
  if [ -n "$planned_ids" ]; then
    available=$(printf '%s\n%s\n' "$available" "$planned_ids" | awk 'NF && !seen[$0]++')
  fi
  if [ -z "$available" ]; then
    die "No module changes and no existing plan. Change a module, or adopt a branch."
  fi
  if ! selected=$(pick_modules "$available"); then
    die "No modules selected."
  fi
  note_legacy_groups "$issue"

  local -a units=() known=() nodes=()
  local unit
  while IFS= read -r unit; do
    [ -z "$unit" ] && continue
    units+=("$unit")
  done <<<"$selected"
  while IFS= read -r unit; do
    [ -z "$unit" ] && continue
    known+=("$unit")
  done < <(active_plan_ids "$issue")
  local -A seen_node=()
  for unit in "${units[@]}" "${known[@]}"; do
    [ -n "$unit" ] || continue
    [ -n "${seen_node[$unit]:-}" ] && continue
    seen_node["$unit"]=1
    nodes+=("$unit")
  done

  local edges_file nodes_file stored_edges
  edges_file=$(mktemp)
  nodes_file=$(mktemp)
  stored_edges=$(mktemp)
  printf '%s\n' "${nodes[@]}" >"$nodes_file"
  local stored_plan stored_dep
  for unit in "${nodes[@]}"; do
    stored_plan=$(get_plan "$issue" "$unit" 2>/dev/null || true)
    [ -n "$stored_plan" ] || continue
    while IFS= read -r stored_dep; do
      [ -n "$stored_dep" ] || continue
      printf '%s\t%s\n' "$unit" "$stored_dep"
    done < <(printf '%s' "$stored_plan" | "$JQ" -r '.depends_on[]?')
  done >"$stored_edges"
  if [ -n "${RIVAAS_DEPS:-}${RIVAAS_DEPS_CLEAR:-}" ]; then
    if ! ask_change_deps "$(printf '%s\n' "${nodes[@]}")" >"$edges_file"; then
      rm -f "$edges_file" "$nodes_file" "$stored_edges"
      die "Dependency selection was cancelled. Nothing was prepared."
    fi
  elif [ -s "$stored_edges" ] && { [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ] || confirm_default_yes "Keep the recorded dependencies?"; }; then
    cp -- "$stored_edges" "$edges_file"
  elif ! ask_change_deps "$(printf '%s\n' "${nodes[@]}")" >"$edges_file"; then
    rm -f "$edges_file" "$nodes_file" "$stored_edges"
    die "Dependency selection was cancelled. Nothing was prepared."
  fi
  rm -f -- "$stored_edges"
  if ! order_plans "$nodes_file" "$edges_file" >/dev/null; then
    rm -f "$edges_file" "$nodes_file"
    die "Those change-level dependencies form a cycle. Drop an edge and try again."
  fi

  local scope_count
  scope_count=$(printf '%s\n' "${nodes[@]}" | awk 'NF && !seen[$0]++' | grep -c . || true)
  PLAN_COUNT=${#units[@]}

  local -A want_desc=()
  local existing current
  for unit in "${units[@]}"; do
    existing=$(get_plan "$issue" "$unit" 2>/dev/null || true)
    if [ -n "$existing" ] && [ "$(printf '%s' "$existing" | "$JQ" '.modules | length')" -gt 1 ]; then
      continue
    fi
    current=""
    if [ -n "$existing" ]; then
      current=$(printf '%s' "$existing" | "$JQ" -r '.description // empty')
    fi
    if [ -z "$current" ]; then
      current=$(describe_fallback "$unit" "$ISSUE_TITLE")
    fi
    want_desc["$unit"]=$(scope_description "$unit" "$current")
  done

  echo "" >&2
  ui_header "Prepare pull requests for #${issue}"
  ui_info "${ISSUE_TITLE}"
  echo "" >&2
  ui_info "Selected scopes:"
  printf '  %s\n' "${units[@]}" >&2
  local known_id known_plan known_sub
  for known_id in "${known[@]}"; do
    local selected_now=0
    for unit in "${units[@]}"; do
      [ "$unit" = "$known_id" ] && selected_now=1
    done
    [ "$selected_now" -eq 1 ] && continue
    known_plan=$(get_plan "$issue" "$known_id" 2>/dev/null || true)
    [ -n "$known_plan" ] || continue
    [ "$(printf '%s' "$known_plan" | "$JQ" '.modules | length')" -gt 1 ] && continue
    known_sub=$(printf '%s' "$known_plan" | "$JQ" -r '.sub_issue // empty')
    if [ "$scope_count" -gt 1 ] && { [ -z "$known_sub" ] || [ "$known_sub" = null ]; }; then
      ui_info "  ${known_id} already has a plan. Select it again to attach a sub-issue. Its branch will not be renamed."
    fi
  done
  echo "" >&2
  ui_info "Planned work:"
  for unit in "${units[@]}"; do
    [ -n "${want_desc[$unit]:-}" ] || continue
    printf '  %s: %s\n' "$unit" "${want_desc[$unit]}" >&2
  done
  echo "" >&2
  if [ -s "$edges_file" ]; then
    ui_info "Dependencies:"
    while IFS= read -r line; do
      [ -z "$line" ] && continue
      printf '  %s requires %s\n' "${line%%$'\t'*}" "${line#*$'\t'}" >&2
    done <"$edges_file"
  else
    ui_info "Dependencies: none"
  fi
  echo "" >&2
  ui_info "Actions:"
  if [ "$scope_count" -gt 1 ]; then
    ui_info "  Create or reuse one sub-issue per module that does not have one"
  else
    ui_info "  Use issue #${issue} directly. No sub-issue."
  fi
  ui_info "  Prepare a branch only for modules whose dependencies are ready"
  echo "" >&2
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    if [ "${RIVAAS_CONFIRM:-}" != 1 ]; then
      rm -f "$edges_file" "$nodes_file"
      die "Set RIVAAS_CONFIRM=1 to create sub-issues and worktrees. Nothing was created."
    fi
  elif ! confirm_default_yes "Continue?"; then
    rm -f "$edges_file" "$nodes_file"
    die "Stopped before creating sub-issues or worktrees."
  fi

  upsert_issue "$issue" "$ISSUE_TITLE" "$base"

  local id branch modules_json depends_json dest plan
  local existing_branch existing_sub existing_pr
  local -a deps=()
  local line dep_on number
  for id in "${units[@]}"; do
    plan=$(get_plan "$issue" "$id" 2>/dev/null || true)
    if [ -n "$plan" ] && [ "$(printf '%s' "$plan" | "$JQ" '.modules | length')" -gt 1 ]; then
      ui_warn "Leaving grouped plan ${id} unchanged."
      continue
    fi
    modules_json=$(json_array "$id")
    deps=()
    while IFS= read -r line; do
      [ -z "$line" ] && continue
      [ "${line%%$'\t'*}" = "$id" ] || continue
      dep_on=${line#*$'\t'}
      deps+=("$dep_on")
    done <"$edges_file"
    if [ "${#deps[@]}" -gt 0 ]; then
      depends_json=$(json_array "${deps[@]}")
    else
      depends_json='[]'
    fi
    existing_branch=""
    existing_sub=""
    existing_pr=""
    if [ -n "$plan" ]; then
      IFS=$'\t' read -r existing_branch existing_sub existing_pr < <(printf '%s' "$plan" | "$JQ" -r '[.branch // "", (.sub_issue // ""), .pr_url // ""] | @tsv')
    elif [ "$scope_count" -gt 1 ]; then
      upsert_plan "$issue" "$(make_plan_json "$id" "$modules_json" "" "" "$depends_json" "${want_desc[$id]}" false "")"
    fi
    SUB_NUMBER=""
    SUB_URL=""
    SUB_LINKED=false
    if [ "$scope_count" -gt 1 ]; then
      ensure_subissue "$issue" "$id" "${want_desc[$id]}" "$issue"
    fi
    number=$issue
    if [ -n "$SUB_NUMBER" ]; then
      number=$SUB_NUMBER
    elif [ -n "$existing_sub" ] && [ "$existing_sub" != null ]; then
      number=$existing_sub
    fi
    if [ -n "$existing_branch" ]; then
      branch=$existing_branch
      if [ "$scope_count" -gt 1 ] && [ "$number" != "$issue" ]; then
        ui_info "Keeping branch ${branch} for ${id}. It was not renamed."
      fi
      if [ -n "$existing_pr" ]; then
        ui_warn "${id} already has ${existing_pr}. Check that it uses Refs #${issue}, not Fixes or Closes. The pull request was not edited."
      fi
    else
      branch=$(branch_for_unit "$id" "$number" "${want_desc[$id]}")
      valid_branch "$branch" || die "Branch name is not valid: ${branch}"
      if branch_exists "$branch"; then
        die "Branch ${branch} already exists. Choose another name. It was not overwritten."
      fi
    fi
    plan=$(make_plan_json "$id" "$modules_json" "$branch" "" "$depends_json" "${want_desc[$id]}" false "")
    upsert_plan "$issue" "$plan"
    ui_info "Branch for ${id}: ${branch}"
  done

  local -a ready=()
  while IFS= read -r id; do
    [ -z "$id" ] && continue
    local waiting=0
    local plan dep selected_now=0
    plan=$(get_plan "$issue" "$id" 2>/dev/null || true)
    [ -n "$plan" ] || continue
    if [ "$(printf '%s' "$plan" | "$JQ" '.modules | length')" -gt 1 ]; then
      continue
    fi
    for unit in "${units[@]}"; do
      [ "$unit" = "$id" ] && selected_now=1
    done
    [ "$selected_now" -eq 1 ] || continue
    while IFS= read -r dep; do
      [ -z "$dep" ] && continue
      if ! plan_dependency_ready "$issue" "$dep"; then
        waiting=1
      fi
    done < <(printf '%s' "$plan" | "$JQ" -r '.depends_on[]?')
    if [ "$waiting" -eq 0 ]; then
      ready+=("$id")
    else
      ui_warn "${id} waits on unpublished dependencies. The plan was kept and nothing was copied."
    fi
  done <"$nodes_file"

  local want="${RIVAAS_PREPARE:-ready}"
  local -a chosen=()
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    if [ "$want" = ready ]; then
      chosen=("${ready[@]+"${ready[@]}"}")
    else
      local item
      for item in $want; do
        local ok=0
        local r
        for r in "${ready[@]+"${ready[@]}"}"; do
          [ "$r" = "$item" ] && ok=1
        done
        [ "$ok" -eq 1 ] || die "${item} is not ready to prepare. Its change-level dependencies are still unpublished."
        chosen+=("$item")
      done
    fi
  else
    if [ "${#ready[@]}" -eq 0 ]; then
      ui_info "Nothing is ready to prepare. Status shows what is waiting."
      rm -f "$edges_file" "$nodes_file"
      return 0
    fi
    ui_info "Ready to prepare now:"
    printf '  %s\n' "${ready[@]}"
    local picked
    picked=$(gum_choose many "Prepare these pull requests now:" "${ready[@]}") || true
    [ -n "$picked" ] || {
      ui_info "Nothing prepared. The plan is saved."
      rm -f "$edges_file" "$nodes_file"
      return 0
    }
    while IFS= read -r id; do
      [ -z "$id" ] && continue
      chosen+=("$id")
    done <<<"$picked"
  fi

  for id in "${chosen[@]+"${chosen[@]}"}"; do
    local plan modules_line
    plan=$(get_plan "$issue" "$id")
    branch=$(printf '%s' "$plan" | "$JQ" -r '.branch')
    mapfile -t modules_line < <(plan_modules "$plan")
    prepare_one_plan "$issue" "$base_sha" "$id" "$branch" "${modules_line[@]}"
    dest=$PREPARED_WORKTREE
    plan=$(printf '%s' "$plan" | "$JQ" --arg worktree "$dest" '.worktree = $worktree')
    upsert_plan "$issue" "$plan"
    echo ""
    ui_ok "Prepared ${id}"
    ui_info "  Branch: ${branch}"
    ui_info "  Worktree: ${dest}"
    ui_info "  Next: cd ${dest} && nix run .#commit"
    ui_info "  Then: nix run .#pr -- create"
  done
  echo ""
  ui_info "The original working tree was not modified. Unrelated changes are still there."
  ui_info "This command did not commit, push, or open a pull request."
  rm -f "$edges_file" "$nodes_file"
}

plan_modules() {
  local plan="$1"
  printf '%s' "$plan" | "$JQ" -r '.modules[]?' | while IFS= read -r name; do
    [ -n "$name" ] || continue
    canonical_group "$name"
  done | awk 'NF && !seen[$0]++'
}

# Scopes introduced by tip since the merge base with base_sha.
# Rename detection is off, so a move is a deletion plus an addition.
# Exit status is the git diff status. Callers must not use a process substitution.
diff_scopes() {
  local base_sha="$1"
  local tip="$2"
  local tmp status path scope
  local -A seen=()
  tmp=$(mktemp)
  if ! "$GIT" diff -z --name-status --no-renames "${base_sha}...${tip}" >"$tmp"; then
    rm -f -- "$tmp"
    printf 'could not diff %s...%s\n' "$base_sha" "$tip" >&2
    return 1
  fi
  while IFS= read -r -d '' status; do
    IFS= read -r -d '' path || {
      rm -f -- "$tmp"
      return 1
    }
    [ -n "$path" ] || continue
    scope=$(scope_in_revs "$path" "$tip" "$base_sha")
    [ -n "$scope" ] && seen["$scope"]=1
  done <"$tmp"
  rm -f -- "$tmp"
  local key
  for key in "${!seen[@]}"; do
    printf '%s\n' "$key"
  done
}

read_scopes() {
  local base_sha="$1"
  local tip="$2"
  local out
  SCOPES=()
  out=$(mktemp)
  if ! diff_scopes "$base_sha" "$tip" >"$out"; then
    rm -f -- "$out"
    return 1
  fi
  local line
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    SCOPES+=("$line")
  done <"$out"
  rm -f -- "$out"
}

adopt_branch() {
  local issue="$1"
  local base="$2"
  local base_sha="$3"
  local branch
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    branch=${RIVAAS_ADOPT_BRANCH:-}
  else
    local -a branch_choices=()
    local name
    while IFS= read -r name; do
      [ -n "$name" ] || continue
      [ "$name" = "$base" ] && continue
      branch_choices+=("$name")
    done < <("$GIT" for-each-ref --format='%(refname:short)' refs/heads/)
    [ "${#branch_choices[@]}" -gt 0 ] || die "No local branch to adopt."
    branch=$(gum_choose one "Branch to adopt" "${branch_choices[@]}") || true
  fi
  [ -n "$branch" ] || die "No branch selected."
  "$GIT" show-ref --verify --quiet "refs/heads/${branch}" || die "No local branch ${branch}."
  if ! read_scopes "$base_sha" "$branch"; then
    die "Could not read the diff for ${branch}. Nothing was adopted."
  fi
  local -a units=("${SCOPES[@]+"${SCOPES[@]}"}")
  [ "${#units[@]}" -gt 0 ] || die "Branch ${branch} does not change a known module relative to ${base}."
  [ "${#units[@]}" -eq 1 ] || die "Branch ${branch} changes more than one scope (${units[*]}). A move across scopes needs to be split. Nothing was adopted."
  local id="${units[0]}"
  local prior
  prior=$(get_plan "$issue" "$id" 2>/dev/null || true)
  if [ -n "$prior" ]; then
    local prior_branch
    prior_branch=$(printf '%s' "$prior" | "$JQ" -r '.branch // empty')
    if [ -n "$prior_branch" ] && [ "$prior_branch" != "$branch" ]; then
      die "Module ${id} already has plan branch ${prior_branch}. Adopt was not recorded. Resolve that plan before adding another branch."
    fi
  fi
  local dest
  ensure_worktree "$branch" "$base_sha"
  dest=$WORKTREE_DEST
  local modules_json plan
  modules_json=$(json_array "$id")
  plan=$(make_plan_json "$id" "$modules_json" "$branch" "$dest" '[]' "" true "")
  if [ -n "$prior" ]; then
    plan=$(printf '%s' "$plan" | "$JQ" 'del(.depends_on)')
  fi
  plan=$(printf '%s' "$plan" | "$JQ" '.adopted = true')
  upsert_issue "$issue" "$ISSUE_TITLE" "$base"
  upsert_plan "$issue" "$plan"
  ui_ok "Adopted ${branch} for ${id}."
  ui_info "No new commit was created. Run 'nix run .#pr -- create' from ${dest} when the branch is ready."
}

link_pr() {
  local issue="$1"
  local base="$2"
  local number
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    number=${RIVAAS_LINK_PR:-}
  else
    number=$(prompt_line "Existing pull request number" "")
  fi
  [[ "$number" =~ ^[0-9]+$ ]] || die "Pull request number must be an integer."
  require_gh
  local json repo
  repo=$(github_repo) || die "No GitHub remote is available to read pull request #${number}."
  json=$("$GH" pr view "$number" --repo "$repo" --json number,url,state,isDraft,headRefName,title) || die "Could not read pull request #${number}."
  local url state head title
  url=$(printf '%s' "$json" | "$JQ" -r '.url')
  state=$(printf '%s' "$json" | "$JQ" -r '.state')
  head=$(printf '%s' "$json" | "$JQ" -r '.headRefName')
  title=$(printf '%s' "$json" | "$JQ" -r '.title')
  local -a units=()
  local row file
  local raw
  raw=$(mktemp)
  if ! "$GH" api --paginate "repos/${repo}/pulls/${number}/files" >"$raw"; then
    rm -f -- "$raw"
    die "Could not read the files in pull request #${number}. It was not linked."
  fi
  local tip base_tip
  tip=$("$GIT" rev-parse --verify --quiet "refs/heads/${head}^{commit}" || true)
  [ -n "$tip" ] || die "Branch ${head} is not in this clone. Fetch it, then link again. The pull request was not linked."
  base_tip=$("$GIT" rev-parse --verify --quiet "origin/${base}^{commit}" || true)
  local -A seen_scope=()
  while IFS= read -r row; do
    [ -n "$row" ] || continue
    if [ -n "$base_tip" ]; then
      file=$(scope_in_revs "$row" "$tip" "$base_tip")
    else
      file=$(scope_in_revs "$row" "$tip")
    fi
    [ -n "$file" ] || continue
    seen_scope["$file"]=1
  done < <("$JQ" -sr '.[] | .[] | .filename, (.previous_filename // empty)' "$raw")
  rm -f -- "$raw"
  local item
  for item in "${!seen_scope[@]}"; do
    units+=("$item")
  done
  [ "${#units[@]}" -gt 0 ] || die "Could not tell which module pull request #${number} changes. It was not linked."
  [ "${#units[@]}" -eq 1 ] || die "Pull request #${number} changes more than one scope (${units[*]}). It was not linked."
  local id="${units[0]}"
  local prior prior_branch prior_pr
  prior=$(get_plan "$issue" "$id" 2>/dev/null || true)
  if [ -n "$prior" ]; then
    prior_branch=$(printf '%s' "$prior" | "$JQ" -r '.branch // empty')
    prior_pr=$(printf '%s' "$prior" | "$JQ" -r '.pr_number // empty')
    if [ -n "$prior_branch" ] && [ "$prior_branch" != "$head" ]; then
      die "Module ${id} already uses branch ${prior_branch}. Pull request #${number} was not linked."
    fi
    if [ -n "$prior_pr" ] && [ "$prior_pr" != null ] && [ "$prior_pr" != "$number" ]; then
      die "Module ${id} is already linked to pull request #${prior_pr}. #${number} was not linked."
    fi
  fi
  local plan
  plan=$(make_plan_json "$id" "$(json_array "$id")" "$head" "" '[]' "" true "")
  plan=$(printf '%s' "$plan" | "$JQ" 'del(.depends_on)')
  plan=$(printf '%s' "$plan" | "$JQ" --argjson num "$number" --arg url "$url" '.pr_number = $num | .pr_url = $url | .adopted = true')
  upsert_issue "$issue" "$ISSUE_TITLE" "$base"
  upsert_plan "$issue" "$plan"
  ui_ok "Linked pull request #${number} (${state}): ${url}"
  ui_info "Title: ${title}"
  ui_info "No duplicate pull request will be created for branch ${head}."
}

require_pr_base() {
  PR_BASE_SHA=""
  case "${BASE_FETCH_STATUS:-skipped}" in
    ok)
      if [ -z "${BASE_REMOTE_SHA:-}" ]; then
        die "Fetch of ${BASE_REMOTE} succeeded but ${BASE_REF} does not exist. Refusing to branch from local ${BASE_BRANCH}."
      fi
      PR_BASE_SHA=$BASE_REMOTE_SHA
      ;;
    skipped|no-remote)
      if [ -n "${BASE_REMOTE_SHA:-}" ]; then
        PR_BASE_SHA=$BASE_REMOTE_SHA
      else
        PR_BASE_SHA=${BASE_LOCAL_SHA:-}
      fi
      ;;
    failed)
      if [ "${RIVAAS_TRUST_REMOTE_BASE:-}" = 1 ] && [ -n "${BASE_REMOTE_SHA:-}" ]; then
        ui_warn "Using last known ${BASE_REF} (${BASE_REMOTE_SHA:0:7}) without a successful fetch. It may be stale."
        PR_BASE_SHA=$BASE_REMOTE_SHA
        return 0
      fi
      if [ "${RIVAAS_NONINTERACTIVE:-}" != 1 ] && [ -n "${BASE_REMOTE_SHA:-}" ]; then
        if confirm_default_no "Use the last known ${BASE_REF} (${BASE_REMOTE_SHA:0:7}) as the branch base? It may be stale. Local-only commits on ${BASE_BRANCH} will not be included."; then
          PR_BASE_SHA=$BASE_REMOTE_SHA
          return 0
        fi
      fi
      die "Refusing to create a pull request branch. Fetch of ${BASE_REMOTE}/${BASE_BRANCH} failed, and there is no confirmed base. Local ${BASE_BRANCH} was not used. Retry with: git fetch ${BASE_REMOTE}"
      ;;
    *)
      die "Refusing to create a pull request branch. The remote base was not checked."
      ;;
  esac
  [ -n "$PR_BASE_SHA" ] || die "No base commit is available."
}

commit_remote_status() {
  local sha="$1"
  local on_remote=0
  if [ -n "${BASE_REMOTE_SHA:-}" ] && "$GIT" merge-base --is-ancestor "$sha" "$BASE_REMOTE_SHA" 2>/dev/null; then
    on_remote=1
  fi
  case "${BASE_FETCH_STATUS:-unknown}" in
    ok)
      if [ "$on_remote" -eq 1 ]; then
        printf 'published\n'
      else
        printf 'local-only\n'
      fi
      ;;
    *)
      if [ -z "${BASE_REMOTE_SHA:-}" ] || [ "$on_remote" -eq 1 ]; then
        printf 'unverified\n'
      else
        printf 'local-only\n'
      fi
      ;;
  esac
}

# Print one row per commit, newest first, at most 20:
# full SHA, abbrev, committer date, subject, remote status. Fields are separated by \x1f.
recent_commit_rows() {
  local base="$1"
  local limit="${2:-20}"
  load_base_context "$base"
  local line full abbrev date subject status
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    full=${line%%$'\x1f'*}
    line=${line#*$'\x1f'}
    abbrev=${line%%$'\x1f'*}
    line=${line#*$'\x1f'}
    date=${line%%$'\x1f'*}
    subject=${line#*$'\x1f'}
    status=$(commit_remote_status "$full")
    printf '%s\x1f%s\x1f%s\x1f%s\x1f%s\n' "$full" "$abbrev" "$date" "$subject" "$status"
  done < <("$GIT" log "refs/heads/${base}" -n "$limit" --format='%H%x1f%h%x1f%cI%x1f%s')
}

commit_choice_label() {
  local abbrev="$1"
  local subject="$2"
  local status="$3"
  local suffix=""
  case "$status" in
    local-only) suffix="  [local only]" ;;
    unverified) suffix="  [unverified]" ;;
  esac
  printf '%s  %s%s\n' "$abbrev" "$subject" "$suffix"
}

reference_commits() {
  local issue="$1"
  local base="$2"
  load_base_context "$base"
  local -a labels=() chosen=()
  local -A label_sha=()
  local line full abbrev date subject status label
  local count=0
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    full=${line%%$'\x1f'*}
    line=${line#*$'\x1f'}
    abbrev=${line%%$'\x1f'*}
    line=${line#*$'\x1f'}
    date=${line%%$'\x1f'*}
    line=${line#*$'\x1f'}
    subject=${line%%$'\x1f'*}
    status=${line#*$'\x1f'}
    label=$(commit_choice_label "$abbrev" "$subject" "$status")
    labels+=("$label")
    label_sha["$label"]=$full
    count=$((count + 1))
  done < <(recent_commit_rows "$base" 20)
  [ "$count" -gt 0 ] || die "No commits on ${base}."

  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    local raw="${RIVAAS_COMMITS:-${RIVAAS_COMMIT:-}}"
    [ -n "$raw" ] || die "Set RIVAAS_COMMITS to the commit SHAs to reference."
    local token resolved
    local -a tokens=()
    local -A seen=()
    IFS=',' read -r -a tokens <<<"$raw"
    for token in "${tokens[@]}"; do
      [ -n "$token" ] || continue
      resolved=$("$GIT" rev-parse --verify "${token}^{commit}") || die "Not a commit: ${token}"
      if ! "$GIT" merge-base --is-ancestor "$resolved" "$BASE_LOCAL_SHA"; then
        die "${resolved} is not on ${base}. Open a pull request from its branch instead."
      fi
      if [ -z "${seen[$resolved]:-}" ]; then
        seen["$resolved"]=1
        chosen+=("$resolved")
      fi
    done
  else
    ui_info "Showing the ${count} newest commit(s) on ${base}."
    ui_info "Space selects. Type to filter. Enter confirms."
    local picked row
    picked=$(gum_filter_many "Select one or more commits:" "${labels[@]}") || {
      ui_info "No commits referenced. Existing state was not changed."
      return 0
    }
    [ -n "$picked" ] || {
      ui_info "No commits referenced. Existing state was not changed."
      return 0
    }
    local -A seen=()
    while IFS= read -r row; do
      [ -n "$row" ] || continue
      full=${label_sha[$row]:-}
      [ -n "$full" ] || die "Could not map a selected row back to a commit."
      if ! "$GIT" merge-base --is-ancestor "$full" "$BASE_LOCAL_SHA"; then
        die "${full} is not on ${base}."
      fi
      if [ -z "${seen[$full]:-}" ]; then
        seen["$full"]=1
        chosen+=("$full")
      fi
    done <<<"$picked"
  fi
  [ "${#chosen[@]}" -gt 0 ] || {
    ui_info "No commits referenced. Existing state was not changed."
    return 0
  }

  local needs_confirm=0 sha
  for sha in "${chosen[@]}"; do
    status=$(commit_remote_status "$sha")
    case "$status" in
      published) ;;
      *) needs_confirm=1 ;;
    esac
  done
  if [ "$needs_confirm" -eq 1 ]; then
    if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
      if [ "${RIVAAS_CONFIRM_LOCAL:-}" != 1 ]; then
        die "Selected commits are not confirmed on the remote. Set RIVAAS_CONFIRM_LOCAL=1 to reference them in local state only. Nothing was saved."
      fi
    elif ! confirm_default_no "Some selected commits are not confirmed on the remote. Reference them in local state only?"; then
      ui_info "No commits referenced. Existing state was not changed."
      return 0
    fi
  fi

  local added subject abbrev committed obj
  added=$("$JQ" -n 'now | todate')
  local -a objects=()
  for sha in "${chosen[@]}"; do
    subject=$("$GIT" log -1 --format='%s' "$sha")
    abbrev=$("$GIT" rev-parse --short=7 "$sha")
    committed=$("$GIT" log -1 --format='%cI' "$sha")
    status=$(commit_remote_status "$sha")
    obj=$("$JQ" -n \
      --arg sha "$sha" \
      --arg subject "$subject" \
      --arg abbrev "$abbrev" \
      --arg status "$status" \
      --arg committed "$committed" \
      --arg added "$added" \
      '{sha: $sha, subject: $subject, abbrev: $abbrev, status: $status, committed_at: $committed, added_at: $added}')
    objects+=("$obj")
  done
  local new_json
  new_json=$(printf '%s\n' "${objects[@]}" | "$JQ" -s '.')
  write_state \
    --arg issue "$issue" --arg title "$ISSUE_TITLE" --arg base "$base" --argjson new "$new_json" \
    "${state_normalize}
    .issues[\$issue] = (.issues[\$issue] // {issue: (\$issue | tonumber), title: \$title, base: \$base, plans: [], references: []})
    | .issues[\$issue].title = \$title
    | .issues[\$issue].base = \$base
    | .issues[\$issue].references = (
        (((.issues[\$issue].references // []) + \$new)
        | reverse | unique_by(.sha) | reverse
        | sort_by([.committed_at, .sha]) | reverse)
      )
    | .issues[\$issue] |= normalize_issue" \
    || die "Could not update local pull request state."
  ui_ok "Referenced ${#chosen[@]} commit(s) on ${base} for #${issue}."
  ui_info "This did not create a commit, branch, or pull request, and it did not change the GitHub issue."
}

cmd_prepare() {
  local issue="${1:-}"
  [[ "$issue" =~ ^[0-9]+$ ]] || die "Usage: pr prepare <issue-number>"
  require_repo_root || exit 1
  need_gum
  warn_if_linked_worktree
  if repo_has_unmerged; then
    die "The index has unmerged files. Resolve them before preparing a pull request."
  fi
  read_issue "$issue"
  maybe_fetch
  local base base_sha action
  base=$(default_branch_name)
  base_sha=$(base_sha_for "$base") || die "Could not resolve ${base}."
  ui_header "Prepare pull requests for #${issue}"
  ui_info "${ISSUE_TITLE}"
  [ -n "$ISSUE_URL" ] && ui_info "$ISSUE_URL"
  ui_info "Base branch: ${base}"
  echo ""
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    action=${RIVAAS_ACTION:-prepare}
  else
    action=$(gum_choose one "What do you want to do?" \
      "Prepare uncommitted changes" \
      "Adopt an existing branch" \
      "Link an existing pull request" \
      "Reference commit(s) on ${base}") || die "No action selected."
  fi
  case "$action" in
    prepare|"Prepare uncommitted changes") prepare_new "$issue" "$base" "$base_sha" ;;
    adopt|"Adopt an existing branch") adopt_branch "$issue" "$base" "$base_sha" ;;
    link|"Link an existing pull request") link_pr "$issue" "$base" ;;
    commit|reference|"Reference commit(s) on ${base}"|"Reference a commit on ${base}") reference_commits "$issue" "$base" ;;
    *) die "Unknown action: ${action}" ;;
  esac
}

render_pr_body() {
  local summary="$1"
  local parent="$2"
  local direct="${3:-}"
  local close_direct="${4:-0}"
  local primary="$5"
  local breaking="${6:-No}"
  local depends="${7:-None}"
  local testing="${8:-Describe the validation you ran.}"
  cat <<EOF
# Summary

${summary}

## Related Issue

EOF
  if [ -n "$direct" ] && [ "$direct" != "$parent" ]; then
    printf 'Refs #%s\n' "$parent"
    if [ "$close_direct" = 1 ]; then
      printf 'Closes #%s\n' "$direct"
    else
      printf 'Refs #%s\n' "$direct"
    fi
  elif [ "$close_direct" = 1 ]; then
    printf 'Closes #%s\n' "$parent"
  else
    printf 'Refs #%s\n' "$parent"
  fi
  cat <<EOF

## Module Scope

**Module:** ${primary}

**Breaking changes:** ${breaking}

## Dependencies

**Depends on:** ${depends}

## Testing

${testing}

## Checklist

- [ ] Relevant tests pass.
- [ ] Changes follow module boundaries and contribution guidelines.
- [ ] Public API or behavior changes are documented.
- [ ] Dependency and breaking-change impacts are identified, if applicable.
EOF
}

current_plan_for_branch() {
  local branch="$1"
  local file
  file=$(state_file)
  [ -f "$file" ] || return 1
  "$JQ" -ce --arg branch "$branch" '
    first(.issues | to_entries[] | .value.plans[]? | select(.branch == $branch))
  ' "$file"
}

issue_for_branch() {
  local branch="$1"
  local file
  file=$(state_file)
  [ -f "$file" ] || return 1
  "$JQ" -er --arg branch "$branch" '
    .issues | to_entries[] | select(any(.value.plans[]?; .branch == $branch)) | .key
  ' "$file" | head -1
}

existing_pr_json() {
  local branch="$1"
  local repo head
  repo=$(github_repo) || return 1
  head=$(pr_head_ref "$branch") || return 1
  "$GH" pr list --repo "$repo" --head "$head" --state all --json number,url,state,isDraft
}

# 0 when local plans and the GitHub sub-issue list both say this issue is single-module.
# A failed lookup does not authorize closure. Historical references are not plans.
parent_may_close() {
  local issue="$1"
  local n repo json total
  n=$(active_plan_ids "$issue" 2>/dev/null | grep -c . || true)
  [ "$n" -le 1 ] || return 1
  repo=$(github_repo 2>/dev/null) || return 1
  json=$("$GH" issue view "$issue" --repo "$repo" --json subIssues,subIssuesSummary 2>/dev/null) || return 1
  total=$(printf '%s' "$json" | "$JQ" -r 'if .subIssues.totalCount != null then .subIssues.totalCount elif .subIssuesSummary.total != null then .subIssuesSummary.total else empty end')
  [ -n "$total" ] || return 1
  [ "$total" -eq 0 ]
}

# True when the body would close this issue. GitHub accepts several keywords and reference forms.
body_closes_issue() {
  local issue="$1"
  local file="$2"
  local word='close[sd]?|fix(es|ed)?|resolve[sd]?'
  grep -Eiq "(^|[^[:alnum:]_])(${word})[[:space:]]+#${issue}([^[:digit:]]|$)" "$file" && return 0
  grep -Eiq "(^|[^[:alnum:]_])(${word})[[:space:]]+[^[:space:]]+#${issue}([^[:digit:]]|$)" "$file" && return 0
  grep -Eiq "(^|[^[:alnum:]_])(${word})[[:space:]]+https?://github.com/[^[:space:]]+/issues/${issue}([^[:digit:]]|$)" "$file" && return 0
  return 1
}

must_draft() {
  local issue="$1"
  local plan="$2"
  local dep
  while IFS= read -r dep; do
    [ -z "$dep" ] && continue
    if ! plan_dependency_ready "$issue" "$dep"; then
      ui_warn "Dependency ${dep} is not merged and released yet. Opening a draft."
      return 0
    fi
  done < <(printf '%s' "$plan" | "$JQ" -r '.depends_on[]?')
  return 1
}

# module: description, or contrib: description. The description comes from
# the branch commit, not from a parent issue that may cover other modules.
default_title() {
  local primary="$1"
  local summary="$2"
  local desc prefix rest
  desc=$(printf '%s\n' "$summary" | sed -n '1p' | sed 's/^[[:space:]]*//;s/[[:space:]]*$//')
  if [[ "$desc" == *:* ]]; then
    prefix=${desc%%:*}
    rest=$(printf '%s' "${desc#*:}" | sed 's/^[[:space:]]*//')
    if [ -n "$rest" ]; then
      printf '%s: %s\n' "$primary" "$rest"
      return 0
    fi
  fi
  [ -n "$desc" ] || desc=update
  printf '%s: %s\n' "$primary" "$desc"
}

cmd_create() {
  require_repo_root || exit 1
  need_gum
  local branch base base_sha ahead
  branch=$("$GIT" rev-parse --abbrev-ref HEAD)
  [ "$branch" != HEAD ] || die "Detached HEAD. Check out the feature branch first."
  maybe_fetch
  base=$(default_branch_name)
  if [ "$branch" = "$base" ]; then
    die "You are on ${base}. Open a feature branch first. A commit that already landed on ${base} can be recorded with 'pr prepare'."
  fi
  base_sha=$(base_sha_for "$base") || die "Could not resolve ${base}."
  ahead=$("$GIT" rev-list --count "${base_sha}..HEAD")
  [ "$ahead" -gt 0 ] || die "This branch has no commits beyond ${base}. Commit with 'nix run .#commit' first. This command does not commit."

  require_gh
  local existing_json existing_url existing_state existing_num
  existing_json=$(existing_pr_json "$branch" 2>/dev/null || printf '%s\n' '[]')
  existing_url=$(printf '%s' "$existing_json" | "$JQ" -r '[.[] | select(.state == "OPEN")][0].url // empty')
  existing_num=$(printf '%s' "$existing_json" | "$JQ" -r '[.[] | select(.state == "OPEN")][0].number // empty')
  if [ -n "$existing_url" ]; then
    local issue_now plan_now
    issue_now=$(issue_for_branch "$branch" 2>/dev/null || true)
    plan_now=$(current_plan_for_branch "$branch" 2>/dev/null || true)
    if [ -n "$plan_now" ] && [ -n "$issue_now" ]; then
      local plan_id
      plan_id=$(printf '%s' "$plan_now" | "$JQ" -r '.id')
      patch_plan "$issue_now" "$plan_id" \
        '.pr_url = $url | .pr_number = (if .pr_number == null or .pr_number == "" or (.pr_number | tostring) == ($num | tostring) then $num else error("refusing to replace " + (.pr_number | tostring) + " with " + ($num | tostring)) end)' \
        --arg url "$existing_url" --argjson num "$existing_num"
      ui_info "Recorded pull request #${existing_num} on the local plan."
    fi
    ui_ok "Pull request already exists: ${existing_url}"
    ui_info "It was not modified."
    exit 0
  fi
  existing_state=$(printf '%s' "$existing_json" | "$JQ" -r '.[0].state // empty')
  if [ "$existing_state" = MERGED ]; then
    die "A merged pull request already exists for ${branch}. No duplicate was created."
  fi
  if [ "$existing_state" = CLOSED ]; then
    die "A closed pull request already exists for ${branch}. Reopen it, or use a new branch. No duplicate was created."
  fi

  local issue plan
  issue=$(issue_for_branch "$branch" 2>/dev/null || true)
  plan=$(current_plan_for_branch "$branch" 2>/dev/null || true)
  if [ -z "$issue" ]; then
    if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
      issue=${RIVAAS_ISSUE:-}
    else
      issue=$(prompt_line "Existing issue number" "")
    fi
  fi
  [[ "$issue" =~ ^[0-9]+$ ]] || die "An existing issue number is required. This command does not create the parent issue."

  if ! read_scopes "$base_sha" HEAD; then
    die "Could not read this branch diff against ${base}. No pull request was created."
  fi
  local -a units=("${SCOPES[@]+"${SCOPES[@]}"}")
  [ "${#units[@]}" -gt 0 ] || die "Could not tell which module this branch changes."
  [ "${#units[@]}" -eq 1 ] || die "This branch changes more than one scope (${units[*]}). A move across scopes needs its own pull requests. Nothing was created."
  local primary="${units[0]}"
  if [ -n "$plan" ]; then
    local planned
    planned=$(printf '%s' "$plan" | "$JQ" -r '.id')
    if [ "$planned" != "$primary" ]; then
      die "The branch changes ${primary}, but the preparation plan is ${planned}. No pull request was created."
    fi
  fi

  local summary commit_subject saved_desc
  commit_subject=$("$GIT" log -1 --pretty=%s)
  saved_desc=""
  if [ -n "$plan" ]; then
    saved_desc=$(printf '%s' "$plan" | "$JQ" -r '.description // empty')
  fi
  if [ -n "$saved_desc" ]; then
    summary=$(default_title "$primary" "$saved_desc")
  else
    summary=$(default_title "$primary" "$commit_subject")
  fi

  local title
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    title=${RIVAAS_TITLE:-$summary}
  else
    title=$(prompt_line "Pull request title" "$summary")
  fi
  [ -n "$title" ] || die "A title is required."

  local sub_issue="" close_direct=0
  if [ -n "$plan" ]; then
    sub_issue=$(printf '%s' "$plan" | "$JQ" -r '.sub_issue // empty')
  fi
  if [ -n "$sub_issue" ] && [ "$sub_issue" != null ] && [ "$sub_issue" != "$issue" ]; then
    if [ "${RIVAAS_CLOSE_SUB:-}" = 1 ] || { [ "${RIVAAS_NONINTERACTIVE:-}" != 1 ] && confirm_default_no "Does this pull request fully complete sub-issue #${sub_issue}?"; }; then
      close_direct=1
    fi
  elif parent_may_close "$issue"; then
    sub_issue=""
    if [ "${RIVAAS_CLOSE_PARENT:-}" = 1 ] || { [ "${RIVAAS_NONINTERACTIVE:-}" != 1 ] && confirm_default_no "Does this pull request fully resolve issue #${issue}?"; }; then
      close_direct=1
    fi
  else
    sub_issue=""
    ui_warn "Issue #${issue} is not a confirmed single-module issue. This pull request will not close it."
  fi

  local depends="None" unresolved=0
  if [ -n "$plan" ]; then
    local dep note="" ref
    while IFS= read -r dep; do
      [ -z "$dep" ] && continue
      ref=$(dependency_ref "$issue" "$dep" "$primary") || unresolved=1
      [ -n "$ref" ] && note="${note}${ref}, "
    done < <(printf '%s' "$plan" | "$JQ" -r '.depends_on[]?')
    note=${note%, }
    [ -n "$note" ] && depends="$note"
  fi

  local breaking="No"
  local testing="Describe the validation you ran."
  local body_file
  body_file=$(mktemp)
  render_pr_body "$summary" "$issue" "$sub_issue" "$close_direct" "$primary" "$breaking" "$depends" "$testing" >"$body_file"

  if [ "${RIVAAS_NONINTERACTIVE:-}" != 1 ]; then
    ui_info "Edit the pull request body. Save with Ctrl-D."
    local edited
    edited=$(ui_gum write --width 80 --height 24 <"$body_file" </dev/tty) || true
    if [ -n "$edited" ]; then
      printf '%s\n' "$edited" >"$body_file"
    fi
  fi
  if { [ "$close_direct" != 1 ] || [ -n "$sub_issue" ]; } && body_closes_issue "$issue" "$body_file"; then
    die "This pull request would close #${issue}. Use Refs #${issue}. A parent with more than one module stays open."
  fi

  local draft=0
  if [ "$unresolved" -eq 1 ]; then
    draft=1
  elif [ -n "$plan" ] && must_draft "$issue" "$plan"; then
    draft=1
  elif [ "${RIVAAS_DRAFT:-auto}" = yes ]; then
    draft=1
  fi

  resolve_github || die "Could not tell which GitHub repository this pull request belongs to."
  local head_ref
  head_ref=$(pr_head_ref "$branch") || die "Could not tell which branch to open against ${GH_REPO}."
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    [ "${RIVAAS_PUSH:-}" = 1 ] || die "Refusing to push without RIVAAS_PUSH=1. Push the branch yourself, then rerun create."
  else
    confirm_default_yes "Push ${branch} to ${PUSH_REMOTE} and open the pull request on ${GH_REPO}?" || die "Not pushed. Nothing was opened."
  fi
  "$GIT" push -u "$PUSH_REMOTE" "HEAD:refs/heads/${branch}" || die "Push failed. No pull request was created."

  local -a args=(pr create --repo "$GH_REPO" --base "$base" --head "$head_ref" --title "$title" --body-file "$body_file")
  if [ "$draft" -eq 1 ]; then
    args+=(--draft)
  fi
  local url
  url=$("$GH" "${args[@]}") || die "gh pr create failed."
  local number
  number=$("$GH" pr view "$url" --repo "$GH_REPO" --json number --jq '.number' 2>/dev/null || true)
  ui_ok "Pull request: ${url}"
  if [ "$draft" -eq 1 ]; then
    ui_info "Opened as a draft because a dependency is still unpublished or you asked for a draft."
  fi
  if [ "$close_direct" = 1 ] && [ -z "$sub_issue" ]; then
    ui_info "This pull request uses Closes #${issue} because you confirmed it finishes that issue."
  elif [ -n "$sub_issue" ]; then
    ui_info "The parent issue is referenced with Refs #${issue}. The module issue is #${sub_issue}."
  else
    ui_info "The parent issue is referenced with Refs #${issue}. This pull request does not close it."
  fi

  if [ -n "$plan" ]; then
    local plan_id
    plan_id=$(printf '%s' "$plan" | "$JQ" -r '.id')
    if [ -n "${number:-}" ]; then
      patch_plan "$issue" "$plan_id" \
        '.pr_url = $url | .pr_number = (if .pr_number == null or .pr_number == "" or (.pr_number | tostring) == ($num | tostring) then $num else error("refusing to replace " + (.pr_number | tostring) + " with " + ($num | tostring)) end)' \
        --arg url "$url" --argjson num "$number"
    else
      patch_plan "$issue" "$plan_id" '.pr_url = $url' --arg url "$url"
    fi
  fi
  rm -f "$body_file"
}

issue_title_from_state() {
  local issue="$1"
  local file
  file=$(state_file)
  [ -f "$file" ] || return 0
  "$JQ" -r --arg issue "$issue" '.issues[$issue].title // empty' "$file"
}

cmd_status() {
  local issue="${1:-}"
  require_repo_root || exit 1
  local file
  file=$(state_file)
  if [ ! -f "$file" ]; then
    ui_info "No local pull request plans. Run 'nix run .#pr -- prepare <issue>'."
    exit 0
  fi
  ui_header "Pull request status"
  local keys
  if [ -n "$issue" ]; then
    keys=$issue
  else
    keys=$("$JQ" -r '.issues | keys[]' "$file")
  fi
  local key
  while IFS= read -r key; do
    [ -z "$key" ] && continue
    local title base
    title=$("$JQ" -r --arg issue "$key" '.issues[$issue].title // ""' "$file")
    base=$("$JQ" -r --arg issue "$key" '.issues[$issue].base // "main"' "$file")
    load_base_context "$base"
    echo ""
    ui_info "Issue #${key}"
    ui_info "${title}"
    echo ""
    ui_info "Module plans"
    local open_plans=0
    local total=0
    while IFS= read -r plan; do
      [ -z "$plan" ] && continue
      total=$((total + 1))
      local id branch worktree pr_url pr_num landed deps desc sub linked live commits progress
      id=$(printf '%s' "$plan" | "$JQ" -r '.id')
      desc=$(printf '%s' "$plan" | "$JQ" -r '.description // empty')
      sub=$(printf '%s' "$plan" | "$JQ" -r '.sub_issue // empty')
      linked=$(printf '%s' "$plan" | "$JQ" -r '.sub_linked // false')
      branch=$(printf '%s' "$plan" | "$JQ" -r '.branch // empty')
      worktree=$(printf '%s' "$plan" | "$JQ" -r '.worktree // empty')
      pr_url=$(printf '%s' "$plan" | "$JQ" -r '.pr_url // empty')
      pr_num=$(printf '%s' "$plan" | "$JQ" -r '.pr_number // empty')
      landed=$(printf '%s' "$plan" | "$JQ" -r '.landed_commit // empty')
      deps=$(printf '%s' "$plan" | "$JQ" -r '(.depends_on // []) | join(", ")')
      [ -n "$deps" ] || deps=none
      mods=$(printf '%s' "$plan" | "$JQ" -r '(.modules // []) | length')
      printf '  %s\n' "$id"
      [ -n "$desc" ] && printf '    description: %s\n' "$desc"
      if [ "$mods" -gt 1 ]; then
        printf '    grouped plan: left unchanged. Split it by hand.\n'
      fi
      if [ -n "$sub" ] && [ "$sub" != null ]; then
        printf '    sub-issue: #%s\n' "$sub"
        if [ "$linked" != true ]; then
          printf '    sub-issue link: not confirmed. Retry prepare to link it.\n'
        fi
      fi
      [ -n "$branch" ] && printf '    branch: %s\n' "$branch"
      [ -n "$worktree" ] && printf '    worktree: %s\n' "$worktree"
      printf '    depends on: %s\n' "$deps"
      live=""
      commits=0
      if [ -n "$worktree" ] && [ -d "$worktree" ]; then
        commits=$("$GIT" -C "$worktree" rev-list --count "${base}..HEAD" 2>/dev/null || printf '0\n')
      fi
      if [ -n "$pr_url" ]; then
        printf '    pull request: %s\n' "$pr_url"
        if [ "${RIVAAS_OFFLINE:-}" != 1 ] && [ -n "$pr_num" ] && { [ -x "$GH" ] || command -v "$GH" >/dev/null 2>&1; }; then
          local -a repo_flag=()
          local repo_name=""
          if repo_name=$(github_repo); then
            repo_flag=(--repo "$repo_name")
          fi
          live=$("$GH" pr view "$pr_num" "${repo_flag[@]}" --json state,isDraft,mergeCommit --jq '[ (if .isDraft then "DRAFT" else .state end), (.mergeCommit.oid // "") ] | join(" ")' 2>/dev/null || true)
        fi
      else
        printf '    pull request: not created\n'
      fi
      progress="Planned"
      local dep_ready=1
      local dep
      while IFS= read -r dep; do
        [ -z "$dep" ] && continue
        plan_dependency_ready "$key" "$dep"
        case $? in
          0) printf '    dependency %s: ready\n' "$dep" ;;
          2)
            printf '    dependency %s: unverified\n' "$dep"
            dep_ready=0
            ;;
          *)
            printf '    dependency %s: waiting\n' "$dep"
            dep_ready=0
            ;;
        esac
      done < <(printf '%s' "$plan" | "$JQ" -r '.depends_on[]?')
      if [ -n "$pr_url" ]; then
        if [ -z "$live" ]; then
          progress="Pull request recorded, remote not checked"
        else
          case "${live%% *}" in
            DRAFT) progress="PR draft" ;;
            OPEN) progress="PR open" ;;
            MERGED)
              progress="Merged"
              local merge_sha="${live#* }"
              local tag_code=1
              if [ -f "$id/go.mod" ] && [ -n "$merge_sha" ]; then
                published_tag_contains "$id" "$merge_sha"
                tag_code=$?
              elif [ ! -f "$id/go.mod" ]; then
                tag_code=0
              fi
              if [ "$tag_code" -eq 0 ] && [ -f "$id/go.mod" ]; then
                progress="Merged and released"
              elif [ "$tag_code" -eq 2 ]; then
                progress="Merged, release unverified"
              elif [ -f "$id/go.mod" ]; then
                progress="Merged, not released"
              fi
              ;;
            CLOSED) progress="Closed without merge" ;;
            *) progress="PR ${live%% *}" ;;
          esac
        fi
      elif [ "$dep_ready" -eq 0 ] && [ -z "$worktree" ]; then
        progress="Waiting for dependencies"
      elif [ -z "$worktree" ]; then
        progress="Ready to prepare"
      elif [ "${commits:-0}" -eq 0 ]; then
        progress="Prepared"
      else
        progress="Committed"
      fi
      if [ "$linked" != true ] && [ -n "$sub" ] && [ "$sub" != null ]; then
        progress="${progress}; sub-issue link incomplete"
      fi
      printf '    status: %s\n' "$progress"
      if [ -n "$landed" ]; then
        printf '    landed commit: %s\n' "$landed"
      fi
      case "$progress" in
        "Merged"*) ;;
        *) open_plans=$((open_plans + 1)) ;;
      esac
    done < <("$JQ" -c --arg issue "$key" '.issues[$issue].plans[]?' "$file")
    echo ""
    ui_info "Historical references"
    local ref_count=0
    local ref sha abbrev subject ref_status
    while IFS= read -r ref; do
      [ -n "$ref" ] || continue
      ref_count=$((ref_count + 1))
      sha=$(printf '%s' "$ref" | "$JQ" -r '.sha')
      abbrev=$(printf '%s' "$ref" | "$JQ" -r '.abbrev // .sha[0:7]')
      subject=$(printf '%s' "$ref" | "$JQ" -r '.subject // ""')
      ref_status=$(printf '%s' "$ref" | "$JQ" -r '.status // "unverified"')
      case "$ref_status" in
        local-only) ref_status="local only" ;;
      esac
      printf '  %s  %s  %s  [%s]\n' "$abbrev" "$sha" "$subject" "$ref_status"
    done < <("$JQ" -c --arg issue "$key" '.issues[$issue].references[]?' "$file")
    if [ "$ref_count" -eq 0 ]; then
      ui_info "  None."
    fi
    echo ""
    if [ "$total" -eq 0 ]; then
      ui_info "No prepared pull requests."
    elif [ "$open_plans" -eq 0 ]; then
      ui_info "Every recorded plan for #${key} is merged or already on ${base}."
      ui_info "Close #${key} only after you have checked that the whole feature is done. This command will not close it."
    else
      ui_info "Issue #${key} stays open. ${open_plans} plan(s) are not merged yet."
      ui_info "Do not put Fixes #${key} on an intermediate pull request."
    fi
    ui_info "Referenced commits are existing history. They do not close #${key}."
  done <<<"$keys"
}

cmd_help() {
  cat <<'EOF'
Usage: nix run .#pr -- <command>

  prepare <issue-number>   Select module changes or reference existing commits
  create                    Open or reuse a pull request for the current branch
  status [issue-number]    Show plans, referenced commits, and dependencies

prepare copies the selected module into a new worktree and leaves the
original working tree alone. Run it again to reference commits already
on the default branch. It does not commit, push, or release.
Commit with: nix run .#commit
Release with: nix run .#release

Contributors without Nix can follow CONTRIBUTING.md. The pull request
template and the PR Policy check are the same either way.
EOF
}

main() {
  local cmd="${1:-help}"
  if [ "$#" -gt 0 ]; then
    shift
  fi
  case "$cmd" in
    prepare) cmd_prepare "$@" ;;
    create) cmd_create "$@" ;;
    status) cmd_status "$@" ;;
    help|-h|--help) cmd_help ;;
    *) die "Unknown command: ${cmd}. Run with help." ;;
  esac
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  main "$@"
fi
