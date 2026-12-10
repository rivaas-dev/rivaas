#!/usr/bin/env bash
# Shared git and module helpers for the commit tool and the PR tool.
# Source this file from bash. Do not execute it directly.
if [ -z "${BASH_VERSION:-}" ]; then
  printf 'scripts/contrib/lib.sh must be sourced from bash\n' >&2
  return 1 2>/dev/null || exit 1
fi
#
# Callers may set GIT, FIND, GUM, and JQ to absolute tool paths.
# Functions assume the current directory is the repository root unless noted.

GIT="${GIT:-git}"
FIND="${FIND:-find}"
JQ="${JQ:-jq}"

# Same xterm colors as nix/lib/colors.nix.
C_HEADER=183
C_SUCCESS=158
C_ERROR=210
C_WARN=222
C_INFO=250
C_ACCENT1=153
C_ACCENT4=229
C_MUTED=245

ui_gum() {
  if [ -n "${GUM:-}" ]; then
    "$GUM" "$@"
  elif [ -n "${gum:-}" ]; then
    "$gum" "$@"
  elif command -v gum >/dev/null 2>&1; then
    command gum "$@"
  else
    return 1
  fi
}

# Gum prompts read the keyboard. A command substitution would otherwise
# attach the pipe, so interactive commands take the terminal explicitly.
ui_prompt() {
  if : </dev/tty 2>/dev/null; then
    ui_gum "$@" </dev/tty
  else
    ui_gum "$@"
  fi
}

ui_error() {
  if ui_gum style --foreground "$C_ERROR" "$*" >&2; then
    return 0
  fi
  printf 'error: %s\n' "$*" >&2
}

ui_info() {
  if ui_gum style --foreground "$C_INFO" "$*" >&2; then
    return 0
  fi
  printf '%s\n' "$*" >&2
}

ui_warn() {
  if ui_gum style --foreground "$C_WARN" "$*" >&2; then
    return 0
  fi
  printf 'warning: %s\n' "$*" >&2
}

ui_ok() {
  if ui_gum style --foreground "$C_SUCCESS" "$*" >&2; then
    return 0
  fi
  printf '%s\n' "$*" >&2
}

ui_header() {
  if ui_gum style --foreground "$C_ACCENT1" --border-foreground "$C_ACCENT1" --bold --border rounded --padding "0 1" "$*" >&2; then
    return 0
  fi
  printf '== %s ==\n' "$*" >&2
}

# Lead line for the block that follows. The title uses the table border color.
# The detail, when present, stays quiet.
ui_section() {
  local title="$1"
  local detail="${2:-}"
  if ! ui_gum style --bold --foreground "$C_ACCENT1" "$title" >&2; then
    printf '%s\n' "$title" >&2
    [ -n "$detail" ] && printf '%s\n' "$detail" >&2
    return 0
  fi
  if [ -n "$detail" ]; then
    ui_gum style --foreground "$C_MUTED" "$detail" >&2 || printf '%s\n' "$detail" >&2
  fi
}

# Issue identity above the module choice. OPEN is mint. Any other state is muted.
ui_issue_line() {
  local issue="$1"
  local state="$2"
  local title="$3"
  local state_color=$C_MUTED
  local state_label left right
  state_label=$(printf '%s' "$state" | tr '[:lower:]' '[:upper:]')
  case "$state_label" in
    OPEN) state_color=$C_SUCCESS ;;
  esac
  if ! left=$(ui_gum style --bold --foreground "$C_ACCENT1" "Issue #${issue}  "); then
    printf 'Issue #%s  %s\n' "$issue" "$state_label" >&2
    [ -n "$title" ] && printf '%s\n' "$title" >&2
    return 0
  fi
  if ! right=$(ui_gum style --bold --foreground "$state_color" "$state_label"); then
    printf 'Issue #%s  %s\n' "$issue" "$state_label" >&2
    [ -n "$title" ] && printf '%s\n' "$title" >&2
    return 0
  fi
  if ! ui_gum join "$left" "$right" >&2; then
    printf 'Issue #%s  %s\n' "$issue" "$state_label" >&2
  fi
  if [ -n "$title" ]; then
    ui_gum style --foreground "$C_MUTED" "$title" >&2 || printf '%s\n' "$title" >&2
  fi
}

require_repo_root() {
  local root
  if ! root=$("$GIT" rev-parse --show-toplevel 2>/dev/null); then
    ui_error "Not in a git repository"
    return 1
  fi
  cd "$root" || return 1
}

# True for the single non-module group. Nix, CI, docs, and other
# repository-wide files share this group.
is_contrib() {
  [ "$1" = contrib ]
}

# Example, benchmark, and integration trees support a parent module.
# The path test matches nix/lib/find-patterns.nix rootModules.
is_auxiliary_dir() {
  case "/$1/" in
    */examples/*|*/example/*|*/benchmarks/*|*/integration/*) return 0 ;;
    *) return 1 ;;
  esac
}

# Publishable module directories. A go.mod in an auxiliary tree or under
# tools/ does not start a new module. A deleted go.mod still counts until
# that deletion is committed.
list_publishable_modules() {
  local gomod dir
  "$FIND" . -name go.mod -type f \
    ! -path '*/tools/*' \
    ! -path '*/examples/*' \
    ! -path '*/example/*' \
    ! -path '*/benchmarks/*' \
    ! -path '*/integration/*' \
    -exec dirname {} \; | sed 's|^\./||'
  while IFS= read -r -d '' gomod; do
    case "$gomod" in
      go.mod|*/go.mod) ;;
      *) continue ;;
    esac
    dir=$(dirname -- "$gomod")
    [ "$dir" = "." ] && continue
    is_auxiliary_dir "$dir" && continue
    case "/$dir/" in
      */tools/*) continue ;;
    esac
    printf '%s\n' "$dir"
  done < <("$GIT" ls-files -d -z)
}

find_modules() {
  list_publishable_modules | LC_ALL=C sort -u
  printf '%s\n' contrib
}

# Path arguments for git log and git diff of one publishable module.
# Example, benchmark, and integration trees belong to the parent for commits
# and pull requests. A release does not treat those trees as the module.
# A nested publishable module is its own release, so it is excluded here.
module_release_paths() {
  local mod="$1"
  local other
  printf '%s\n' \
    "$mod" \
    ":(exclude,glob)$mod/examples/**" \
    ":(exclude,glob)$mod/**/examples/**" \
    ":(exclude,glob)$mod/example/**" \
    ":(exclude,glob)$mod/**/example/**" \
    ":(exclude,glob)$mod/benchmarks/**" \
    ":(exclude,glob)$mod/**/benchmarks/**" \
    ":(exclude,glob)$mod/integration/**" \
    ":(exclude,glob)$mod/**/integration/**"
  while IFS= read -r other; do
    [ -n "$other" ] || continue
    case "$other" in
      "$mod"/*)
        printf ':(exclude)%s\n' "$other"
        printf ':(exclude,glob)%s/**\n' "$other"
        ;;
    esac
  done < <(list_publishable_modules | LC_ALL=C sort -u)
}

# Fills MODULE_PATHS from module_release_paths.
set_module_paths() {
  MODULE_PATHS=()
  local line
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    MODULE_PATHS+=("$line")
  done < <(module_release_paths "$1")
}

# Commit prefix used in tag and commit subjects. Modules keep their path.
shorten_prefix() {
  printf '%s\n' "$1"
}

# Keep commits whose prefix (the text before the first colon) names this
# module. A contrib: commit is not a module release. Commits with no
# colon stay, so older unscoped messages still count. History is not rewritten.
filter_commits_by_scope() {
  local mod="$1"
  local short_name base_name line msg scope
  short_name=$(shorten_prefix "$mod")
  base_name=$(basename -- "$mod")
  while IFS= read -r line || [ -n "$line" ]; do
    [ -n "$line" ] || continue
    msg=$(printf '%s\n' "$line" | sed 's/^[a-f0-9]* //')
    if [[ "$msg" == *:* ]]; then
      scope=${msg%%:*}
      case "$scope" in
        "$mod"|"$short_name"|"$base_name")
          printf '%s\n' "$line"
          ;;
      esac
    else
      printf '%s\n' "$line"
    fi
  done
  return 0
}

# Middleware lives at the repository root, so no module is excluded here.
filter_router_commits() {
  cat
}

# Log commits that can require a release of this module.
# range is empty to log the history of HEAD, or a git revision such as tag..HEAD.
module_log() {
  local range="$1"
  local mod="$2"
  set_module_paths "$mod"
  if [ -n "$range" ]; then
    "$GIT" log --oneline "$range" -- "${MODULE_PATHS[@]}"
  else
    "$GIT" log --oneline HEAD -- "${MODULE_PATHS[@]}"
  fi
}

# Same path filter as module_log, with a full hash and the subject.
# tip is used only when range is empty.
module_subjects() {
  local range="$1"
  local mod="$2"
  local tip="${3:-HEAD}"
  set_module_paths "$mod"
  if [ -n "$range" ]; then
    "$GIT" log --format='%H %s' "$range" -- "${MODULE_PATHS[@]}"
  else
    "$GIT" log --format='%H %s' "$tip" -- "${MODULE_PATHS[@]}"
  fi
}

# True when this directory is a publishable module in the working tree or in HEAD.
publishable_module_dir() {
  local dir="$1"
  [ -n "$dir" ] && [ "$dir" != "." ] || return 1
  is_auxiliary_dir "$dir" && return 1
  if [ -f "$dir/go.mod" ]; then
    return 0
  fi
  "$GIT" cat-file -e "HEAD:$dir/go.mod" 2>/dev/null
}

# Nearest publishable module. Auxiliary go.mod directories are skipped so
# app/examples and router/benchmarks stay with their parent.
owning_module() {
  local path="$1"
  local dir
  dir=$(dirname -- "$path")
  [ "$dir" = "." ] && return 0
  while [ -n "$dir" ] && [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if publishable_module_dir "$dir"; then
      printf '%s\n' "$dir"
      return 0
    fi
    dir=$(dirname -- "$dir")
  done
}

# Publishable module, or contrib when no parent module owns the path.
category_for_path() {
  local path="$1"
  local owner
  [ -n "$path" ] || return 0
  owner=$(owning_module "$path")
  if [ -n "$owner" ]; then
    printf '%s\n' "$owner"
    return 0
  fi
  printf '%s\n' contrib
}

# Map a stored group name onto the current publishable module.
# Old plans may name an example or benchmark directory.
canonical_group() {
  local name="$1"
  local parent
  [ -n "$name" ] || return 0
  if is_contrib "$name"; then
    printf '%s\n' contrib
    return 0
  fi
  if is_auxiliary_dir "$name"; then
    parent=$(category_for_path "$name/go.mod")
    if [ -n "$parent" ]; then
      printf '%s\n' "$parent"
      return 0
    fi
    printf '%s\n' contrib
    return 0
  fi
  printf '%s\n' "$name"
}

# JSON object of auxiliary directory -> parent group. Used to rewrite old plans.
auxiliary_parent_json() {
  local gomod dir parent
  local tmp
  tmp=$(mktemp)
  while IFS= read -r gomod; do
    [ -n "$gomod" ] || continue
    dir=$(dirname -- "$gomod")
    dir=${dir#./}
    is_auxiliary_dir "$dir" || continue
    parent=$(category_for_path "$dir/go.mod")
    [ -n "$parent" ] || parent=contrib
    printf '%s\t%s\n' "$dir" "$parent"
  done < <("$FIND" . -name go.mod -type f) >"$tmp"
  if [ ! -s "$tmp" ]; then
    rm -f -- "$tmp"
    printf '%s\n' '{}'
    return 0
  fi
  "$JQ" -R -s '
    split("\n")
    | map(select(length > 0) | split("\t") | {(.[0]): .[1]})
    | add // {}
  ' "$tmp"
  rm -f -- "$tmp"
}

# Fill STAT_* from git status. Includes individual untracked files (-uall)
# so a new directory is not collapsed into one entry.
load_status() {
  STAT_XY=()
  STAT_PATH=()
  STAT_OLD=()
  local -a recs=()
  local i=0 xy path old
  mapfile -d '' recs < <("$GIT" status --porcelain=v1 -z -uall)
  while [ "$i" -lt "${#recs[@]}" ]; do
    xy=${recs[$i]}
    i=$((i + 1))
    [ -z "$xy" ] && continue
    path=${xy:3}
    xy=${xy:0:2}
    old=""
    case "$xy" in
      R?|C?|?R|?C)
        old=$path
        path=${recs[$i]}
        i=$((i + 1))
        ;;
    esac
    STAT_XY+=("$xy")
    STAT_PATH+=("$path")
    STAT_OLD+=("$old")
  done
}

status_count() {
  printf '%s\n' "${#STAT_PATH[@]}"
}

# kind for one status row: staged, unstaged, both, deleted, untracked, renamed, unmerged, skip
status_kind() {
  local xy="$1"
  case "$xy" in
    UU|AA|DD|AU|UA|DU|UD) printf '%s\n' unmerged ;;
    '??') printf '%s\n' untracked ;;
    AD) printf '%s\n' skip ;;
    R?|C?|?R|?C) printf '%s\n' renamed ;;
    D?) printf '%s\n' deleted ;;
    ?D) printf '%s\n' deleted ;;
    '  ') printf '%s\n' skip ;;
    ?' ') printf '%s\n' staged ;;
    ' '?) printf '%s\n' unstaged ;;
    *) printf '%s\n' both ;;
  esac
}

path_in_unit() {
  local unit="$1"
  local path="$2"
  local got
  got=$(category_for_path "$path")
  [ "$got" = "$unit" ]
}

# NUL triples: kind, path, extra.
# extra is the old path for renames and empty otherwise.
list_module_changes() {
  local unit="$1"
  local i xy path old kind side
  load_status
  for i in "${!STAT_PATH[@]}"; do
    xy=${STAT_XY[$i]}
    path=${STAT_PATH[$i]}
    old=${STAT_OLD[$i]}
    kind=$(status_kind "$xy")
    [ "$kind" = skip ] && continue
    if [ "$kind" = deleted ]; then
      case "$xy" in
        ' '?) kind=unstaged ;;
        *) kind=staged ;;
      esac
    fi
    side=0
    if path_in_unit "$unit" "$path"; then
      side=1
    fi
    if [ -n "$old" ] && path_in_unit "$unit" "$old"; then
      side=1
    fi
    [ "$side" -eq 1 ] || continue
    printf '%s\0%s\0%s\0' "$kind" "$path" "$old"
  done
}

# NUL-delimited paths that a module commit should stage.
list_module_paths() {
  local unit="$1"
  local kind path old
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      renamed)
        [ -n "$old" ] && printf '%s\0' "$old"
        printf '%s\0' "$path"
        ;;
      unmerged|skip) ;;
      *) printf '%s\0' "$path" ;;
    esac
  done < <(list_module_changes "$unit")
}

count_changes() {
  local unit="$1"
  local staged=0 unstaged=0 untracked=0
  local kind path old
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      staged|deleted|renamed) staged=$((staged + 1)) ;;
      unstaged) unstaged=$((unstaged + 1)) ;;
      untracked) untracked=$((untracked + 1)) ;;
      both) staged=$((staged + 1)); unstaged=$((unstaged + 1)) ;;
      unmerged) ;;
    esac
  done < <(list_module_changes "$unit")
  printf '%s %s %s\n' "$staged" "$unstaged" "$untracked"
}

print_module_changes() {
  local unit="$1"
  local kind path old label
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      staged)
        if [ ! -e "$path" ] && [ ! -L "$path" ]; then
          label="[deleted] $path"
        else
          label="[staged] $path"
        fi
        ;;
      unstaged)
        if [ ! -e "$path" ] && [ ! -L "$path" ]; then
          label="[deleted] $path"
        else
          label="[modified] $path"
        fi
        ;;
      both) label="[staged+modified] $path" ;;
      deleted) label="[deleted] $path" ;;
      untracked) label="[untracked] $path" ;;
      renamed) label="[renamed] $old -> $path" ;;
      unmerged) label="[unmerged] $path" ;;
      *) label="[$kind] $path" ;;
    esac
    case "$kind" in
      staged|renamed) ui_gum style --foreground "$C_SUCCESS" "  $label" || printf '  %s\n' "$label" ;;
      unstaged|both) ui_gum style --foreground "$C_ACCENT4" "  $label" || printf '  %s\n' "$label" ;;
      deleted|unmerged) ui_gum style --foreground "$C_ERROR" "  $label" || printf '  %s\n' "$label" ;;
      *) ui_gum style --foreground "$C_ACCENT1" "  $label" || printf '  %s\n' "$label" ;;
    esac
  done < <(list_module_changes "$unit")
}

# Prints a warning and returns 0 when files match no module and no category.
check_outside_changes() {
  local _modules="${1:-}"
  local outside=0
  local i path old owner
  load_status
  for i in "${!STAT_PATH[@]}"; do
    path=${STAT_PATH[$i]}
    old=${STAT_OLD[$i]}
    owner=$(category_for_path "$path")
    if [ -z "$owner" ] && [ -n "$old" ]; then
      owner=$(category_for_path "$old")
    fi
    if [ -z "$owner" ]; then
      outside=$((outside + 1))
    fi
  done
  if [ "$outside" -gt 0 ]; then
    echo ""
    ui_warn "  $outside file(s) changed outside known modules"
    return 0
  fi
  return 1
}

repo_has_unmerged() {
  local i kind
  load_status
  for i in "${!STAT_PATH[@]}"; do
    kind=$(status_kind "${STAT_XY[$i]}")
    if [ "$kind" = unmerged ]; then
      return 0
    fi
  done
  return 1
}

# Renames and copies whose endpoints belong to different units.
# Prints "old<TAB>new<TAB>old_unit<TAB>new_unit" for each one.
# Uses a temporary index so untracked files participate in rename detection
# without changing the real index.
collect_cross_renames() {
  local tmp
  local -a recs=()
  local i=0 st old new ou nu
  tmp=$(mktemp)
  rm -f "$tmp"
  GIT_INDEX_FILE=$tmp "$GIT" read-tree HEAD
  GIT_INDEX_FILE=$tmp "$GIT" add -A
  mapfile -d '' recs < <(GIT_INDEX_FILE=$tmp "$GIT" diff -M --cached --name-status -z HEAD)
  rm -f "$tmp"
  while [ "$i" -lt "${#recs[@]}" ]; do
    st=${recs[$i]}
    i=$((i + 1))
    case "$st" in
      R*|C*)
        old=${recs[$i]}; i=$((i + 1))
        new=${recs[$i]}; i=$((i + 1))
        ou=$(category_for_path "$old")
        nu=$(category_for_path "$new")
        if [ -n "$ou" ] && [ -n "$nu" ] && [ "$ou" != "$nu" ]; then
          printf '%s\t%s\t%s\t%s\n' "$old" "$new" "$ou" "$nu"
        fi
        ;;
      *)
        i=$((i + 1))
        ;;
    esac
  done
}

# Returns 1 when a rename crosses the boundary of the selected units.
# Arguments are unit names. With no arguments, any cross-unit rename fails.
selection_is_safe() {
  local -a selected=("$@")
  local line old new ou nu
  local hit_old hit_new
  local unsafe=0
  local s
  if repo_has_unmerged; then
    ui_error "The index has unmerged files. Resolve them, then try again."
    return 1
  fi
  while IFS= read -r line; do
    [ -z "$line" ] && continue
    old=${line%%$'\t'*}
    new=${line#*$'\t'}
    ou=${new#*$'\t'}
    new=${new%%$'\t'*}
    nu=${ou#*$'\t'}
    ou=${ou%%$'\t'*}
    if [ "${#selected[@]}" -eq 0 ]; then
      unsafe=1
      printf 'rename crosses modules: %s (%s) -> %s (%s)\n' "$old" "$ou" "$new" "$nu" >&2
      continue
    fi
    hit_old=0
    hit_new=0
    for s in "${selected[@]}"; do
      [ "$s" = "$ou" ] && hit_old=1
      [ "$s" = "$nu" ] && hit_new=1
    done
    if [ "$hit_old" -ne "$hit_new" ]; then
      unsafe=1
      printf 'rename crosses modules: %s (%s) -> %s (%s)\n' "$old" "$ou" "$new" "$nu" >&2
    fi
  done < <(collect_cross_renames)
  [ "$unsafe" -eq 0 ]
}

# Stage and commit only the given paths.
# A missing path is recorded as a deletion. Previously staged paths that are
# not listed stay staged.
commit_paths() {
  local msgfile="$1"
  shift
  if [ "$#" -eq 0 ]; then
    ui_error "No files to commit"
    return 1
  fi
  if [ ! -f "$msgfile" ]; then
    ui_error "Commit message file is missing"
    return 1
  fi
  local path
  local -a present=() missing=()
  for path in "$@"; do
    if [ -e "$path" ] || [ -L "$path" ]; then
      present+=("$path")
    else
      missing+=("$path")
    fi
  done
  if [ "${#present[@]}" -gt 0 ]; then
    "$GIT" add -- "${present[@]}" || return 1
  fi
  if [ "${#missing[@]}" -gt 0 ]; then
    "$GIT" rm -q --ignore-unmatch -- "${missing[@]}" || return 1
  fi
  "$GIT" commit -F "$msgfile" --only -- "$@"
}

# Write the complete worktree diff for one module. No byte cap.
# Tracked paths use git diff, which exits 0 when the diff is readable.
# An untracked path uses git diff --no-index, which exits 1 when the files differ.
# Exit codes above 1 are failures. Sensitive paths are named and not copied in.
write_module_diff() {
  local dest="$1"
  local unit="$2"
  local kind path old status
  local -a tracked=() untracked=() show=()
  : >"$dest" || return 1
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      untracked) untracked+=("$path") ;;
      renamed)
        [ -n "$old" ] && tracked+=("$old")
        tracked+=("$path")
        ;;
      unmerged|skip) ;;
      *) tracked+=("$path") ;;
    esac
  done < <(list_module_changes "$unit")
  for path in ${tracked[@]+"${tracked[@]}"}; do
    if declare -F sensitive_path >/dev/null 2>&1 && sensitive_path "$path"; then
      printf 'Sensitive file omitted from the diff: %s\n' "$path" >>"$dest"
      continue
    fi
    show+=("$path")
  done
  if [ "${#show[@]}" -gt 0 ]; then
    "$GIT" diff HEAD -- "${show[@]}" >>"$dest" || return 1
  fi
  local u
  for u in ${untracked[@]+"${untracked[@]}"}; do
    if declare -F sensitive_path >/dev/null 2>&1 && sensitive_path "$u"; then
      printf 'Sensitive file omitted from the diff: %s\n' "$u" >>"$dest"
      continue
    fi
    "$GIT" diff --no-index -- /dev/null "$u" >>"$dest"
    status=$?
    if [ "$status" -gt 1 ]; then
      return 1
    fi
  done
  return 0
}

# SHA-256 of the Git outcome for one module.
# present lines are the mode and blob Git will commit, including binary and
# sensitive files. absent lines are deletions and rename sources.
# The digest is sha256sum of that manifest. It is not a hash of the AI diff,
# and git hash-object is not called SHA-256 here.
# A temporary index is used so clean filters run without touching the real index.
sha256_file() {
  local file="$1"
  local bin sum
  bin=${SHA256SUM:-sha256sum}
  if [ ! -x "$bin" ] && ! command -v "$bin" >/dev/null 2>&1; then
    printf 'sha256sum is not available. The change fingerprint was not computed.\n' >&2
    return 1
  fi
  sum=$("$bin" -- "$file") || return 1
  printf '%s\n' "${sum%% *}"
}

# Mode and blob of the worktree file, as git add would record them.
present_entry() {
  local path="$1"
  local index out line mode oid
  index=$(mktemp)
  out=$(mktemp)
  rm -f -- "$index"
  if ! GIT_INDEX_FILE="$index" "$GIT" read-tree HEAD \
    || ! GIT_INDEX_FILE="$index" "$GIT" add -- "$path" \
    || ! GIT_INDEX_FILE="$index" "$GIT" ls-files -s -z -- "$path" >"$out"
  then
    rm -f -- "$index" "$out"
    return 1
  fi
  rm -f -- "$index"
  # ls-files -z ends each record with NUL. A command substitution would drop it.
  IFS= read -r -d '' line <"$out" || true
  rm -f -- "$out"
  [ -n "$line" ] || return 1
  mode=${line%% *}
  oid=${line#* }
  oid=${oid%% *}
  [ -n "$mode" ] && [ -n "$oid" ] || return 1
  printf '%s\t%s\n' "$mode" "$oid"
}

# Sorted manifest for the selected worktree changes of one module.
write_worktree_manifest() {
  local unit="$1"
  local base="$2"
  local dest="$3"
  local kind path old failed entry mode oid raw side
  raw=$(mktemp)
  failed=0
  printf 'base\t%s\n' "$base" >"$raw"
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      unmerged|skip) continue ;;
    esac
    if [ "$kind" = renamed ] && [ -n "$old" ]; then
      # porcelain -z lists the current path, then the original path. The
      # fields above are stored the other way around, so use the worktree.
      # A missing path is the rename source. An unchanged path is a copy source.
      for side in "$path" "$old"; do
        if [ ! -e "$side" ] && [ ! -L "$side" ]; then
          printf 'absent\t%s\n' "$side" >>"$raw"
          continue
        fi
        if "$GIT" cat-file -e "HEAD:${side}" 2>/dev/null \
          && "$GIT" diff --quiet HEAD -- "$side"; then
          continue
        fi
        if ! entry=$(present_entry "$side"); then
          printf 'Could not fingerprint %s.\n' "$side" >&2
          failed=1
          break
        fi
        mode=${entry%%$'\t'*}
        oid=${entry#*$'\t'}
        printf 'present\t%s\t%s\t%s\n' "$mode" "$oid" "$side" >>"$raw"
      done
      [ "$failed" -eq 0 ] || break
      continue
    fi
    if [ ! -e "$path" ] && [ ! -L "$path" ]; then
      printf 'absent\t%s\n' "$path" >>"$raw"
      continue
    fi
    if ! entry=$(present_entry "$path"); then
      printf 'Could not fingerprint %s.\n' "$path" >&2
      failed=1
      break
    fi
    mode=${entry%%$'\t'*}
    oid=${entry#*$'\t'}
    printf 'present\t%s\t%s\t%s\n' "$mode" "$oid" "$path" >>"$raw"
  done < <(list_module_changes "$unit")
  if [ "$failed" -ne 0 ]; then
    rm -f -- "$raw"
    return 1
  fi
  LC_ALL=C sort -o "$dest" "$raw"
  rm -f -- "$raw"
}

# Accept exit 0 and exit 1. This git exits 0 after writing a diff.
# Exit 1 is the status some git versions use when the trees differ.
# A status above 1 means git could not produce the diff.
# The "||" records the status so set -e does not stop the script on exit 1.
run_diff_tree() {
  local rc=0
  "$@" || rc=$?
  [ "$rc" -le 1 ]
}

# Append outcome lines for the tree diff from $1 to $2.
# A rename records the old path as absent and the new path as present.
# The caller adds the reviewed base line and sorts.
append_tree_diff_manifest() {
  local from="$1"
  local to="$2"
  local dest="$3"
  local meta path newpath newmode newoid status raw failed=0
  raw=$(mktemp)
  # -M keeps a rename's old path in the manifest. D followed by A hashes the same.
  if ! run_diff_tree "$GIT" diff-tree -M -r --raw -z "$from" "$to" >"$raw"; then
    rm -f -- "$raw"
    return 1
  fi
  while IFS= read -r -d '' meta && IFS= read -r -d '' path; do
    [ -n "$meta" ] || continue
    meta=${meta#:}
    # shellcheck disable=SC2086
    set -- $meta
    newmode=$2
    newoid=$4
    status=$5
    case "$status" in
      A|M|T)
        printf 'present\t%s\t%s\t%s\n' "$newmode" "$newoid" "$path" >>"$dest"
        ;;
      D)
        printf 'absent\t%s\n' "$path" >>"$dest"
        ;;
      R*)
        IFS= read -r -d '' newpath || failed=1
        [ "$failed" -eq 0 ] || break
        printf 'absent\t%s\n' "$path" >>"$dest"
        printf 'present\t%s\t%s\t%s\n' "$newmode" "$newoid" "$newpath" >>"$dest"
        ;;
      C*)
        IFS= read -r -d '' newpath || failed=1
        [ "$failed" -eq 0 ] || break
        printf 'present\t%s\t%s\t%s\n' "$newmode" "$newoid" "$newpath" >>"$dest"
        ;;
      *)
        failed=1
        break
        ;;
    esac
  done <"$raw"
  rm -f -- "$raw"
  [ "$failed" -eq 0 ]
}

# Sorted manifest for the diff of one commit against its parent.
# The base line is the reviewed contribution base, not the parent commit.
write_commit_manifest() {
  local commit="$1"
  local base="$2"
  local dest="$3"
  local parent raw
  parent=$("$GIT" rev-parse "${commit}^" 2>/dev/null) || return 1
  raw=$(mktemp)
  printf 'base\t%s\n' "$base" >"$raw"
  if ! append_tree_diff_manifest "$parent" "$commit" "$raw"; then
    rm -f -- "$raw"
    return 1
  fi
  LC_ALL=C sort -o "$dest" "$raw"
  rm -f -- "$raw"
}

# Sorted manifest for the complete diff from the reviewed base to a tip.
# This is the final tree difference, so a merge commit cannot hide a change.
write_range_manifest() {
  local base="$1"
  local head="$2"
  local dest="$3"
  local raw
  raw=$(mktemp)
  printf 'base\t%s\n' "$base" >"$raw"
  if ! append_tree_diff_manifest "$base" "$head" "$raw"; then
    rm -f -- "$raw"
    return 1
  fi
  LC_ALL=C sort -o "$dest" "$raw"
  rm -f -- "$raw"
}

module_change_sha256() {
  local unit="$1"
  local base="$2"
  local manifest sum
  manifest=$(mktemp)
  if ! write_worktree_manifest "$unit" "$base" "$manifest"; then
    rm -f -- "$manifest"
    return 1
  fi
  sum=$(sha256_file "$manifest") || {
    rm -f -- "$manifest"
    return 1
  }
  rm -f -- "$manifest"
  printf '%s\n' "$sum"
}

commit_change_sha256() {
  local commit="$1"
  local base="$2"
  local manifest sum
  manifest=$(mktemp)
  if ! write_commit_manifest "$commit" "$base" "$manifest"; then
    rm -f -- "$manifest"
    return 1
  fi
  sum=$(sha256_file "$manifest") || {
    rm -f -- "$manifest"
    return 1
  }
  rm -f -- "$manifest"
  printf '%s\n' "$sum"
}

# SHA-256 of every selected module together.
# This is the reviewed contribution. It is not a hash of the AI diff,
# and it is not the concatenation of the per-module digests.
contribution_change_sha256() {
  local base="$1"
  shift
  local unit part raw sum
  raw=$(mktemp)
  printf 'base\t%s\n' "$base" >"$raw"
  for unit in "$@"; do
    part=$(mktemp)
    if ! write_worktree_manifest "$unit" "$base" "$part"; then
      rm -f -- "$raw" "$part"
      return 1
    fi
    awk -F '\t' '$1 != "base"' "$part" >>"$raw"
    rm -f -- "$part"
  done
  LC_ALL=C sort -o "$raw" "$raw"
  sum=$(sha256_file "$raw") || {
    rm -f -- "$raw"
    return 1
  }
  rm -f -- "$raw"
  printf '%s\n' "$sum"
}

# SHA-256 of the final tree diff from the reviewed base to a tip.
range_change_sha256() {
  local base="$1"
  local head="$2"
  local manifest sum
  manifest=$(mktemp)
  if ! write_range_manifest "$base" "$head" "$manifest"; then
    rm -f -- "$manifest"
    return 1
  fi
  sum=$(sha256_file "$manifest") || {
    rm -f -- "$manifest"
    return 1
  }
  rm -f -- "$manifest"
  printf '%s\n' "$sum"
}

# NUL-separated paths in a tree diff, including both sides of a rename.
diff_paths_z() {
  local from="$1"
  local to="$2"
  local meta path newpath status raw failed=0
  raw=$(mktemp)
  # -M reports the old path and the new path, so both sides are scoped.
  if ! run_diff_tree "$GIT" diff-tree -M -r --raw -z "$from" "$to" >"$raw"; then
    rm -f -- "$raw"
    return 1
  fi
  while IFS= read -r -d '' meta && IFS= read -r -d '' path; do
    [ -n "$meta" ] || continue
    meta=${meta#:}
    # shellcheck disable=SC2086
    set -- $meta
    status=${5:-}
    case "$status" in
      A|M|T|D)
        printf '%s\0' "$path"
        ;;
      R*|C*)
        IFS= read -r -d '' newpath || failed=1
        [ "$failed" -eq 0 ] || break
        printf '%s\0%s\0' "$path" "$newpath"
        ;;
      *)
        failed=1
        break
        ;;
    esac
  done <"$raw"
  rm -f -- "$raw"
  [ "$failed" -eq 0 ]
}

module_diff_text() {
  local unit="$1"
  local limit="${2:-20000}"
  local tmp kind path old
  local -a tracked=() untracked=()
  tmp=$(mktemp)
  while IFS= read -r -d '' kind && IFS= read -r -d '' path && IFS= read -r -d '' old; do
    case "$kind" in
      untracked) untracked+=("$path") ;;
      renamed)
        [ -n "$old" ] && tracked+=("$old")
        tracked+=("$path")
        ;;
      unmerged|skip) ;;
      *) tracked+=("$path") ;;
    esac
  done < <(list_module_changes "$unit")
  {
    if [ "${#tracked[@]}" -gt 0 ]; then
      "$GIT" diff HEAD -- "${tracked[@]}" || true
    fi
    local u
    for u in "${untracked[@]+"${untracked[@]}"}"; do
      "$GIT" diff --no-index -- /dev/null "$u" || true
    done
  } >"$tmp" || true
  RIVAAS_DIFF_FULL_SIZE=$(wc -c <"$tmp" | tr -d ' ')
  if [ "$RIVAAS_DIFF_FULL_SIZE" -gt "$limit" ]; then
    RIVAAS_DIFF_TRUNCATED=1
  else
    RIVAAS_DIFF_TRUNCATED=0
  fi
  head -c "$limit" "$tmp"
  rm -f "$tmp"
}

state_file() {
  local common
  common=$("$GIT" rev-parse --git-common-dir)
  case "$common" in
    /*) ;;
    *) common="$PWD/$common" ;;
  esac
  printf '%s/rivaas/pr-state.json\n' "$common"
}

ensure_state_file() {
  local f
  f=$(state_file)
  mkdir -p -- "$(dirname -- "$f")"
  if [ ! -f "$f" ]; then
    printf '%s\n' '{"issues":{}}' >"$f"
  fi
  printf '%s\n' "$f"
}

# 0 and one module id when this branch belongs to exactly one prepared plan.
# 1 when no plan records this branch, so a normal module commit is still available.
# 2 when the branch maps to several modules or to a grouped plan.
prepared_branch_module() {
  local branch file any ids n id_count
  branch=$("$GIT" rev-parse --abbrev-ref HEAD 2>/dev/null) || return 1
  [ "$branch" != HEAD ] || return 1
  file=$(state_file)
  [ -f "$file" ] || return 1
  any=$("$JQ" -r --arg branch "$branch" '[.issues[]?.plans[]? | select(.branch == $branch)] | length' "$file")
  [ "${any:-0}" -gt 0 ] || return 1
  ids=$("$JQ" -r --arg branch "$branch" '
    [.issues[]?.plans[]?
      | select(.branch == $branch)
      | select(((.modules // []) | length) == 1)
      | .modules[0]] | unique | .[]
  ' "$file")
  n=$(printf '%s\n' "$ids" | sed '/^$/d' | grep -c . || true)
  if [ "$n" -ne 1 ]; then
    ui_error "Branch ${branch} does not map to one module. No commit was created."
    return 2
  fi
  id_count=$("$JQ" -r --arg branch "$branch" '
    [.issues[]?.plans[]? | select(.branch == $branch) | .id] | unique | length
  ' "$file")
  if [ "${id_count:-0}" -ne 1 ]; then
    ui_error "Branch ${branch} is recorded under more than one plan. No commit was created."
    return 2
  fi
  printf '%s\n' "$ids"
}

# ---- module dependency graph ----

declare -gA RIVAAS_MODPATH=()
declare -gA RIVAAS_LS_REMOTE=()
GOCMD="${GO:-go}"
TSORT="${TSORT:-tsort}"

# Scope of a path using the working tree and any given revisions.
# A module that exists only on the branch, or only on the base, still counts.
# POLICY_WORKTREE=1 also accepts a go.mod that exists only in the worktree.
# Committed checks leave that unset and pass the base and head revisions.
scope_in_revs() {
  local path="$1"
  shift
  local dir rev
  dir=$(dirname -- "$path")
  [ "$dir" = "." ] && {
    printf '%s\n' contrib
    return 0
  }
  while [ -n "$dir" ] && [ "$dir" != "." ] && [ "$dir" != "/" ]; do
    if ! is_auxiliary_dir "$dir"; then
      if { [ "$#" -eq 0 ] || [ "${POLICY_WORKTREE:-}" = 1 ]; } && [ -f "$dir/go.mod" ]; then
        printf '%s\n' "$dir"
        return 0
      fi
      for rev in "$@"; do
        [ -n "$rev" ] || continue
        if "$GIT" cat-file -e "${rev}:${dir}/go.mod" 2>/dev/null; then
          printf '%s\n' "$dir"
          return 0
        fi
      done
    fi
    dir=$(dirname -- "$dir")
  done
  printf '%s\n' contrib
}

load_module_index() {
  [ "${RIVAAS_MODINDEX_LOADED:-}" = 1 ] && return 0
  local dir mpath json
  RIVAAS_MODPATH=()
  while IFS= read -r dir; do
    [ -n "$dir" ] || continue
    [ -f "$dir/go.mod" ] || continue
    if ! json=$("$GOCMD" mod edit -json "$dir/go.mod"); then
      ui_error "Could not parse ${dir}/go.mod"
      return 1
    fi
    mpath=$(printf '%s' "$json" | "$JQ" -r '.Module.Path // empty')
    [ -n "$mpath" ] || continue
    RIVAAS_MODPATH["$mpath"]=$dir
  done < <(list_publishable_modules)
  RIVAAS_MODINDEX_LOADED=1
}

# Module directories required by this unit. Direct and indirect requirements
# are both hints. This does not decide a change-level dependency.
declared_dep_dirs() {
  local unit="$1"
  local gomod="$unit/go.mod"
  local json mpath dir
  [ -f "$gomod" ] || return 0
  load_module_index || return 1
  if ! json=$("$GOCMD" mod edit -json "$gomod"); then
    ui_error "Could not parse ${gomod}"
    return 1
  fi
  while IFS= read -r mpath; do
    [ -n "$mpath" ] || continue
    dir=${RIVAAS_MODPATH[$mpath]:-}
    [ -n "$dir" ] || continue
    [ "$dir" = "$unit" ] && continue
    printf '%s\n' "$dir"
  done < <(printf '%s' "$json" | "$JQ" -r '.Require[]?.Path')
}

# GNU tsort. Edges are "dependent<TAB>dependency".
# Identical pairs declare isolated nodes. A real self-edge is rejected first.
# Prints nothing usable when the graph has a cycle.
order_plans() {
  local nodes_file="$1"
  local edges_file="$2"
  local node dep on
  local -A known=()
  local input out
  input=$(mktemp)
  while IFS= read -r node; do
    [ -n "$node" ] || continue
    known["$node"]=1
    printf '%s %s\n' "$node" "$node"
  done <"$nodes_file" >"$input"
  while IFS=$'\t' read -r dep on || [ -n "${dep:-}" ]; do
    [ -n "${dep:-}" ] || continue
    if [ -z "${known[$dep]:-}" ] || [ -z "${known[$on]:-}" ]; then
      printf 'dependency %s -> %s is not one of the plans for this issue\n' "$dep" "$on" >&2
      rm -f -- "$input"
      return 2
    fi
    if [ "$dep" = "$on" ]; then
      printf 'self-dependency is not valid: %s\n' "$dep" >&2
      rm -f -- "$input"
      return 2
    fi
    printf '%s %s\n' "$on" "$dep" >>"$input"
  done <"$edges_file"
  out=$(mktemp)
  if ! "$TSORT" "$input" >"$out"; then
    printf 'dependency cycle\n' >&2
    rm -f -- "$input" "$out"
    return 2
  fi
  cat "$out"
  rm -f -- "$input" "$out"
}

slugify() {
  local s="$1"
  s=$(printf '%s' "$s" | tr '[:upper:]' '[:lower:]')
  s=$(printf '%s' "$s" | sed -E 's/[^a-z0-9]+/-/g; s/^-+//; s/-+$//; s/-+/-/g')
  printf '%s\n' "$s" | cut -c1-40
}

slug_from_url() {
  local url="${1%.git}"
  case "$url" in
    git@github.com:*) url=${url#git@github.com:} ;;
    https://github.com/*) url=${url#https://github.com/} ;;
    ssh://git@github.com/*) url=${url#ssh://git@github.com/} ;;
    *) return 1 ;;
  esac
  printf '%s\n' "$url"
}

default_branch_name() {
  local b
  b=$("$GIT" symbolic-ref --quiet --short refs/remotes/origin/HEAD 2>/dev/null || true)
  b=${b#origin/}
  if [ -n "$b" ]; then
    printf '%s\n' "$b"
    return 0
  fi
  if "$GIT" show-ref --verify --quiet refs/heads/main; then
    printf '%s\n' main
    return 0
  fi
  if "$GIT" show-ref --verify --quiet refs/heads/master; then
    printf '%s\n' master
    return 0
  fi
  printf '%s\n' main
}

# Resolve the published base for a local branch.
# Prefers the branch's configured upstream (main@{upstream}) over origin,
# because origin is not always the remote that publishes this repository.
# Sets BASE_BRANCH, BASE_REMOTE, BASE_REF, BASE_LOCAL_SHA, BASE_REMOTE_SHA.
load_base_context() {
  local branch="${1:-}"
  local upstream=""
  if [ -z "$branch" ]; then
    branch=$(default_branch_name)
  fi
  BASE_BRANCH=$branch
  BASE_REMOTE=""
  BASE_REF=""
  BASE_LOCAL_SHA=""
  BASE_REMOTE_SHA=""
  if "$GIT" show-ref --verify --quiet "refs/heads/${branch}"; then
    BASE_LOCAL_SHA=$("$GIT" rev-parse "refs/heads/${branch}")
    upstream=$("$GIT" rev-parse --abbrev-ref "${branch}@{upstream}" 2>/dev/null || true)
  else
    BASE_LOCAL_SHA=$("$GIT" rev-parse HEAD)
  fi
  if [ -n "$upstream" ] && [[ "$upstream" == */* ]] && [[ "$upstream" != *"@{upstream}"* ]]; then
    BASE_REMOTE=${upstream%%/*}
    BASE_REF="refs/remotes/${upstream}"
  elif "$GIT" remote get-url origin >/dev/null 2>&1; then
    BASE_REMOTE=origin
    BASE_REF="refs/remotes/origin/${branch}"
  fi
  if [ -n "$BASE_REF" ] && "$GIT" show-ref --verify --quiet "$BASE_REF"; then
    BASE_REMOTE_SHA=$("$GIT" rev-parse "$BASE_REF")
  fi
}

base_sha_for() {
  local branch="$1"
  load_base_context "$branch"
  if [ -n "$BASE_REMOTE_SHA" ]; then
    printf '%s\n' "$BASE_REMOTE_SHA"
    return 0
  fi
  if [ -n "$BASE_LOCAL_SHA" ]; then
    printf '%s\n' "$BASE_LOCAL_SHA"
    return 0
  fi
  return 1
}

# One ls-remote snapshot per remote for this process. Nothing is written under refs/.
remote_tag_list() {
  local remote="$1"
  if [ -n "${RIVAAS_LS_REMOTE[$remote]:-}" ] && [ -f "${RIVAAS_LS_REMOTE[$remote]}" ]; then
    printf '%s\n' "${RIVAAS_LS_REMOTE[$remote]}"
    return 0
  fi
  local file
  file=$(mktemp)
  if ! "$GIT" ls-remote --tags "$remote" >"$file"; then
    rm -f -- "$file"
    return 1
  fi
  RIVAAS_LS_REMOTE["$remote"]=$file
  printf '%s\n' "$file"
}

# JSON for a go.mod blob. The working tree file is not read.
mod_json_at() {
  local rev="$1"
  local path="$2"
  local tmp code
  "$GIT" cat-file -e "${rev}:${path}" 2>/dev/null || return 1
  tmp=$(mktemp)
  if ! "$GIT" show "${rev}:${path}" >"$tmp"; then
    rm -f -- "$tmp"
    return 1
  fi
  "$GOCMD" mod edit -json "$tmp" >"${tmp}.json"
  code=$?
  if [ "$code" -eq 0 ]; then
    cat "${tmp}.json"
  fi
  rm -f -- "$tmp" "${tmp}.json"
  return "$code"
}

# 0 and REQ_VERSION set. 1 missing require. 2 unreadable. 3 not a release tag.
# CONSUMER_REV and DEP_REV are commits. Uncommitted go.mod edits are ignored.
# go mod edit -json reads a temporary copy and does not download modules.
required_version() {
  local primary="$1"
  local unit="$2"
  local consumer_rev="${3:-HEAD}"
  local dep_rev="${4:-$consumer_rev}"
  local dep_json path cons_json
  REQ_VERSION=""
  [ "$primary" = "$unit" ] && return 0
  command -v "$GOCMD" >/dev/null 2>&1 || return 2
  "$GIT" cat-file -e "${consumer_rev}^{commit}" 2>/dev/null || return 2
  "$GIT" cat-file -e "${dep_rev}^{commit}" 2>/dev/null || return 2
  if ! dep_json=$(mod_json_at "$dep_rev" "$unit/go.mod"); then
    return 2
  fi
  path=$(printf '%s' "$dep_json" | "$JQ" -r '.Module.Path // empty')
  [ -n "$path" ] || return 2
  if ! cons_json=$(mod_json_at "$consumer_rev" "$primary/go.mod"); then
    return 2
  fi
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

# 0 when a published tag contains sha, 1 when none does, 2 when unverified.
# Optional fourth argument requires that exact tag name (app/v1.2.0).
# Local tags are not read, created, or deleted.
published_tag_contains() {
  local unit="$1"
  local sha="$2"
  local remote="${3:-${BASE_REMOTE:-}}"
  local want="${4:-}"
  TAG_READY_NAME=""
  [ -n "$sha" ] && [ -n "$remote" ] || return 2
  "$GIT" cat-file -e "${sha}^{commit}" 2>/dev/null || return 2
  [ -n "${BASE_REMOTE_SHA:-}" ] || return 2
  "$GIT" merge-base --is-ancestor "$sha" "$BASE_REMOTE_SHA" 2>/dev/null || return 1
  local list names name commit
  list=$(remote_tag_list "$remote") || return 2
  if [ -n "$want" ]; then
    names=$want
  else
    names=$(awk -F'\t' -v prefix="refs/tags/${unit}/v" '
      index($2, prefix) == 1 {
        sub(/\^\{\}$/, "", $2)
        sub(/^refs\/tags\//, "", $2)
        print $2
      }
    ' "$list" | sort -u | sort -V)
  fi
  while IFS= read -r name; do
    [ -n "$name" ] || continue
    [[ "$name" == "$unit"/v* ]] || continue
    commit=$(awk -F'\t' -v peeled="refs/tags/${name}^{}" '$2 == peeled { print $1; exit }' "$list")
    if [ -z "$commit" ]; then
      commit=$(awk -F'\t' -v plain="refs/tags/${name}" '$2 == plain { print $1; exit }' "$list")
    fi
    [ -n "$commit" ] || continue
    if ! "$GIT" cat-file -e "${commit}^{commit}" 2>/dev/null; then
      "$GIT" fetch --no-tags "$remote" "refs/tags/${name}" >/dev/null 2>&1 || return 2
      local fetched
      fetched=$("$GIT" rev-parse "FETCH_HEAD^{commit}" 2>/dev/null) || return 2
      [ "$fetched" = "$commit" ] || return 2
    fi
    if "$GIT" merge-base --is-ancestor "$sha" "${commit}^{commit}" 2>/dev/null; then
      TAG_READY_NAME=$name
      return 0
    fi
    [ -z "$want" ] || return 1
  done <<<"$names"
  return 1
}

clean_ai_output() {
  printf '%s\n' "$1" | sed 's/^"//;s/"$//' | sed "s/^'//;s/'$//" | sed 's/^[[:space:]]*//;s/[[:space:]]*$//'
}

strip_markdown() {
  sed '/^```/d'
}

# Drop HTML comments. A comment may span lines. The result is not rendered text.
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

# Return 0 when prose outside a fenced code block contains an em dash.
prose_has_em_dash() {
  awk -v dash="$(printf '\342\200\224')" '
    /^```/ { fence = !fence; next }
    fence { next }
    index($0, dash) { found = 1 }
    END { exit found ? 0 : 1 }
  '
}

# Structural problems in the Breaking Changes section, one per line.
# The first argument is a file with one affected module name per line.
# The section text is read from stdin, after HTML comments are removed.
# Codes: empty, not-a-list, none-mixed, unknown-module, duplicate-module,
# ungrouped, headings-only, alert-without-breaks, bullet-after-alert,
# duplicate-alert, empty-alert, repeated-label, missing-label, nested, mkdocs.
# A TIP alert outside this section is ignored. The caller strips comments.
breaking_structure_problems() {
  local modules_file="$1"
  awk -v modules_file="$modules_file" '
    function load_modules() {
      nmodules = 0
      while ((getline line < modules_file) > 0) {
        if (line == "") continue
        allowed[line] = 1
        nmodules++
      }
      close(modules_file)
    }
    function flush_alert(   key, prior) {
      if (!in_alert) return
      if (migration == 0) print "missing-label"
      else if (migration > 1) print "repeated-label"
      if (content == "") print "empty-alert"
      key = (current == "" ? "(root)" : current)
      if (alerts[key] >= 1) print "duplicate-alert"
      alerts[key]++
      prior = (current == "" ? root_bullets : bullets[current])
      if (prior + 0 == 0) print "alert-without-breaks"
      if (nmodules > 1 && current == "") print "ungrouped"
      seen_alert = 1
      in_alert = 0
      migration = 0
      content = ""
    }
    function heading_name(line,   s) {
      s = line
      sub(/^###[[:space:]]+/, "", s)
      sub(/[[:space:]]+$/, "", s)
      if (s ~ /^`.*`$/) s = substr(s, 2, length(s) - 2)
      return s
    }
    BEGIN { load_modules() }
    $0 == "## Breaking Changes" { grab = 1; next }
    grab && /^## / { exit }
    !grab { next }
    /^```/ { fence = !fence; next }
    fence { next }
    in_alert && /^>/ {
      line = substr($0, 2)
      sub(/^[[:space:]]+/, "", line)
      if (line ~ /^\*\*Migration\*\*[[:space:]]*$/) migration++
      else if (line != "") content = content line
      next
    }
    in_alert { flush_alert() }
    /^[[:space:]]+>[[:space:]]*\[!TIP\]/ { print "nested"; next }
    /^-[[:space:]].*\[!TIP\]/ { print "nested"; next }
    tolower($0) ~ /^!!![[:space:]]+(tip|info|note|warning)([[:space:]]|$)/ { print "mkdocs"; next }
    /^>[[:space:]]*\[!TIP\][[:space:]]*$/ { in_alert = 1; next }
    /^###[[:space:]]+/ {
      name = heading_name($0)
      seen_heading = 1
      if (allowed[name] != 1) print "unknown-module\t" name
      if (seen_name[name] == 1) print "duplicate-module\t" name
      seen_name[name] = 1
      current = name
      next
    }
    /^[-*][[:space:]]/ {
      seen_bullet = 1
      key = (current == "" ? "(root)" : current)
      if (alerts[key] >= 1) print "bullet-after-alert"
      if (current == "") {
        root_bullets++
        if (nmodules > 1) print "ungrouped"
      } else bullets[current]++
      next
    }
    /^None\.[[:space:]]*$/ { seen_none = 1; next }
    /^[[:space:]]*$/ { next }
    { seen_other = 1; if (nmodules > 1 && current == "") print "ungrouped" }
    END {
      flush_alert()
      for (name in seen_name) if (bullets[name] + 0 == 0) print "headings-only\t" name
      if (seen_none && (seen_bullet || seen_heading || seen_alert || seen_other)) print "none-mixed"
      else if (!seen_none && !seen_bullet && !seen_other && !seen_heading && !seen_alert) print "empty"
      else if (!seen_none && !seen_bullet) print "not-a-list"
    }
  '
}

# One JSON object from a file. Cursor Agent sometimes wraps the object in prose.
# Prints compact JSON. Returns non-zero when no object is present.
read_json() {
  local file="$1"
  if "$JQ" -e 'type == "object"' "$file" >/dev/null 2>&1; then
    "$JQ" -c . "$file"
    return 0
  fi
  "$JQ" -e -Rs '
    (index("{")) as $i
    | (rindex("}")) as $j
    | if $i == null or $j == null or $j < $i then error("no object") else .[$i:$j+1] | fromjson end
    | select(type == "object")
  ' "$file" 2>/dev/null
}

# Sets GH_REPO, PUSH_REMOTE, and PUSH_FORK_OWNER.
# GH_REPO is the repository that publishes pull requests. A fork's parent wins
# when GitHub reports one. Callers that push tags must still pick a remote
# whose URL is that repository.
resolve_publish_remote() {
  local url slug json parent fork
  load_base_context || return 1
  [ -n "${BASE_REMOTE:-}" ] || return 1
  [ -n "${BASE_REMOTE_SHA:-}" ] || return 1
  url=$("$GIT" config --get "remote.${BASE_REMOTE}.url" 2>/dev/null || true)
  [ -n "$url" ] || url=$("$GIT" remote get-url "$BASE_REMOTE" 2>/dev/null || true)
  slug=$(slug_from_url "$url" 2>/dev/null || true)
  [ -n "$slug" ] || return 1
  GH_REPO=$slug
  PUSH_REMOTE=$BASE_REMOTE
  PUSH_FORK_OWNER=""
  if json=$("$GH" repo view "$slug" --json nameWithOwner,isFork,parent 2>/dev/null); then
    parent=$(printf '%s' "$json" | "$JQ" -r '.parent.nameWithOwner // empty')
    if [ -n "$parent" ]; then
      GH_REPO=$parent
      fork=$(printf '%s' "$json" | "$JQ" -r '.nameWithOwner // empty')
      PUSH_FORK_OWNER=${fork%%/*}
    fi
  fi
  return 0
}
