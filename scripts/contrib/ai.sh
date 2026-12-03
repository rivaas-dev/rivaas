# shellcheck shell=bash
# Shared Cursor Agent invocation for commit messages and pull request text.
# Source this file from bash. Prompt text stays with the caller.
if [ -z "${BASH_VERSION:-}" ]; then
  printf 'scripts/contrib/ai.sh must be sourced from bash\n' >&2
  return 1 2>/dev/null || exit 1
fi

AI_TIMEOUT_SEC="${AI_TIMEOUT_SEC:-60}"
TIMEOUT="${TIMEOUT:-timeout}"

# True when the path should not be named in a prompt.
sensitive_path() {
  case "$1" in
    *.pem|*.key|*.p12|*.pfx|*.env|*.env.*|*id_rsa|*id_rsa.*|*id_dsa|*id_ecdsa|*id_ed25519) return 0 ;;
    *credentials*|*secret*|*password*|*/.ssh/*|*/.netrc|*/.npmrc|*/.pypirc) return 0 ;;
  esac
  return 1
}

# Rewrite a prompt file in place. Removes key blocks and token-shaped strings.
ai_redact_file() {
  local file="$1"
  local tmp
  tmp=$(mktemp)
  awk '
    /-----BEGIN [A-Z ]*PRIVATE KEY-----/ { skip = 1; next }
    skip && /-----END [A-Z ]*PRIVATE KEY-----/ { skip = 0; print "[redacted private key]"; next }
    skip { next }
    { print }
  ' "$file" \
    | sed -E \
      -e 's/AKIA[0-9A-Z]{16}/[redacted]/g' \
      -e 's/ghp_[A-Za-z0-9]{20,}/[redacted]/g' \
      -e 's/github_pat_[A-Za-z0-9_]{20,}/[redacted]/g' \
      -e 's/sk-[A-Za-z0-9]{20,}/[redacted]/g' \
      >"$tmp"
  mv -- "$tmp" "$file"
}

cursor_agent_status() {
  AI_ERROR=""
  if [ -z "${CURSOR_AGENT:-}" ] || [ ! -x "$CURSOR_AGENT" ]; then
    AI_ERROR="Cursor Agent is not available. The description was not invented."
    return 1
  fi
  local status code=0
  status=$("$CURSOR_AGENT" status 2>&1) || code=$?
  if printf '%s\n' "$status" | grep -qi 'not logged in'; then
    AI_ERROR="Cursor Agent is not logged in. Run: cursor-agent login"
    return 1
  fi
  if [ "$code" -ne 0 ]; then
    AI_ERROR="Cursor Agent status failed with status ${code}."
    [ -n "$status" ] && AI_ERROR="${AI_ERROR}"$'\n'"${status}"
    return 1
  fi
  return 0
}

# Offer login when a person is at the terminal. Does not write .cursor/cli.json
# and does not pass --trust.
cursor_agent_ensure_login() {
  cursor_agent_status && return 0
  if [ "${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
    return 1
  fi
  if ! printf '%s\n' "${AI_ERROR:-}" | grep -qi 'not logged in'; then
    return 1
  fi
  ui_error "$AI_ERROR"
  if ! ui_gum confirm "Login now?" </dev/tty; then
    return 1
  fi
  NO_OPEN_BROWSER=1 "$CURSOR_AGENT" login || true
  cursor_agent_status
}

# Ask mode receives the prompt as one argument. A prompt that does not fit
# is rejected. The diff is not trimmed to make it fit.
prompt_fits_argument() {
  local file="$1"
  local max size env_size
  max=$(getconf ARG_MAX 2>/dev/null || printf '%s' 2097152)
  size=$(wc -c <"$file" | tr -d ' ')
  if [ -r /proc/self/environ ]; then
    env_size=$(wc -c </proc/self/environ | tr -d ' ')
  else
    env_size=0
  fi
  if [ $((size + env_size + 8192)) -ge "$max" ]; then
    AI_ERROR="The prompt is ${size} bytes and does not fit in one Cursor Agent argument. The diff was not shortened, and no contribution was created."
    return 1
  fi
  return 0
}

# Run a redacted prompt in ask mode. Ask mode does not write files.
# The process working directory is temporary. --workspace is this repository
# when one is available, so Cursor applies the trust decision already made for
# that directory. That pairing is not a filesystem sandbox: the agent is not
# confined to the temporary directory. --trust, --force, and --yolo are not
# passed. Prints the model text. Sets AI_ERROR and returns non-zero on failure.
cursor_agent_text() {
  local prompt_file="$1"
  local secs="${2:-$AI_TIMEOUT_SEC}"
  local work workspace prompt err out code
  AI_ERROR=""
  cursor_agent_status || return 1
  if [ ! -f "$prompt_file" ]; then
    AI_ERROR="The prompt file is missing."
    return 1
  fi
  prompt=$(mktemp)
  cp -- "$prompt_file" "$prompt"
  ai_redact_file "$prompt"
  if ! prompt_fits_argument "$prompt"; then
    rm -f -- "$prompt"
    return 1
  fi
  work=$(mktemp -d)
  workspace=$("${GIT:-git}" rev-parse --show-toplevel 2>/dev/null || true)
  [ -n "$workspace" ] || workspace=$work
  err=$(mktemp)
  out=$(mktemp)
  if (
    cd "$work" && "$TIMEOUT" "$secs" "$CURSOR_AGENT" \
      --mode ask \
      --workspace "$workspace" \
      --model auto \
      -p \
      --output-format text \
      "$(cat "$prompt")" >"$out" 2>"$err"
  )
  then
    code=0
  else
    code=$?
  fi
  rm -rf -- "$work"
  rm -f -- "$prompt"
  if [ "$code" -ne 0 ]; then
    if [ "$code" -eq 124 ]; then
      AI_ERROR="Cursor Agent timed out after ${secs} seconds. Workspace trust was not changed."
    else
      AI_ERROR=$(tail -c 1500 "$err" 2>/dev/null || true)
      [ -n "$AI_ERROR" ] || AI_ERROR="Cursor Agent failed with status ${code}."
      AI_ERROR="${AI_ERROR}"$'\n'"Workspace trust was not changed."
    fi
    rm -f -- "$err" "$out"
    return 1
  fi
  if [ ! -s "$out" ]; then
    AI_ERROR="Cursor Agent returned no text. $(tail -c 500 "$err" 2>/dev/null || true)"
    rm -f -- "$err" "$out"
    return 1
  fi
  cat "$out"
  rm -f -- "$err" "$out"
}
