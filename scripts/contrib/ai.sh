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

# Describe a Cursor Agent failure without treating it as a shortened diff.
# A timeout, a killed process, an authentication failure, and a context-limit
# report are different limits. None of them means the prompt was trimmed.
cursor_agent_failure() {
  local code="$1"
  local errfile="$2"
  local secs="$3"
  local tail
  tail=$(tail -c 1500 "$errfile" 2>/dev/null || true)
  case "$code" in
    124)
      AI_ERROR="Cursor Agent timed out after ${secs} seconds. This is an execution timeout. The prompt was not shortened, and workspace trust was not changed."
      ;;
    126|127)
      AI_ERROR="Cursor Agent could not be started (status ${code}). The prompt was not shortened."
      ;;
    137)
      AI_ERROR="Cursor Agent was killed (status 137). This usually means the process ran out of memory. It is not an operating-system argument limit. The prompt was not shortened."
      ;;
    *)
      if printf '%s' "$tail" | grep -Eqi 'argument list too long|E2BIG'; then
        AI_ERROR="The operating system rejected the Cursor Agent process (argument list too long). The prompt itself was passed on standard input and was not shortened."
      elif printf '%s' "$tail" | grep -Eqi 'not logged in|authentication|unauthorized|login'; then
        AI_ERROR="Cursor Agent authentication failed. The prompt was not shortened. ${tail}"
      elif printf '%s' "$tail" | grep -Eqi 'workspace trust|not trusted'; then
        AI_ERROR="Cursor Agent stopped on a workspace trust check. Trust was not changed. The prompt was not shortened. ${tail}"
      elif printf '%s' "$tail" | grep -Eqi 'context length|maximum context|context window|too many tokens'; then
        AI_ERROR="Cursor Agent reported a model context limit. The prompt was passed through in full and was not shortened. ${tail}"
      else
        AI_ERROR="${tail:-Cursor Agent failed with status ${code}.}"
        AI_ERROR="${AI_ERROR}"$'\n'"The prompt was passed on standard input and was not shortened. Workspace trust was not changed."
      fi
      ;;
  esac
}

# Run a redacted prompt in ask mode. Ask mode does not write files.
# The process working directory is temporary. --workspace is this repository
# when one is available, so Cursor applies the trust decision already made for
# that directory. That pairing is not a filesystem sandbox: the agent is not
# confined to the temporary directory. --trust, --force, and --yolo are not
# passed.
#
# The prompt is the standard input of the process, not a command argument.
# cursor-agent 2026.12.02-5c6ebdc reads that stream only when standard input
# is not a terminal and no prompt argument was given (build-prompt.ts). It
# trims leading and trailing whitespace. Passing the prompt as one argument
# is subject to MAX_ARG_STRLEN (32 pages, including the terminating NUL),
# which getconf ARG_MAX does not report. A response does not prove that the
# model used every byte of the prompt.
# Prints the model text. Sets AI_ERROR and returns non-zero on failure.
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
  if [ ! -s "$prompt" ]; then
    AI_ERROR="The prompt is empty after redaction. Nothing was sent to Cursor Agent."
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
      <"$prompt" >"$out" 2>"$err"
  )
  then
    code=0
  else
    code=$?
  fi
  rm -rf -- "$work"
  rm -f -- "$prompt"
  if [ "$code" -ne 0 ]; then
    cursor_agent_failure "$code" "$err" "$secs"
    rm -f -- "$err" "$out"
    return 1
  fi
  if [ ! -s "$out" ]; then
    AI_ERROR="Cursor Agent returned no text. The prompt was not shortened. $(tail -c 500 "$err" 2>/dev/null || true)"
    rm -f -- "$err" "$out"
    return 1
  fi
  cat "$out"
  rm -f -- "$err" "$out"
}
