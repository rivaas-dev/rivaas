# Module commit app: stage and commit changes per module with AI-generated messages
{ pkgs, lib }:

let
  # =============================================================================
  # Configuration Constants
  # =============================================================================
  cfg = {
    aiTimeoutSec = 60;           # Timeout for AI message generation
    diffTruncateBytes = 20000;   # ~400-500 lines, keeps AI context manageable
    complexChangeThreshold = 5;  # Files changed before using multi-line commit format
    editorWidth = 80;            # Width for multi-line commit editor
    editorHeight = 10;           # Height for multi-line commit editor
    inputWidth = 72;             # Width for single-line commit input (git convention)
  };

  # Shared with the PR tool. Module discovery, path ownership, and commit
  # isolation live in this file so a module commit cannot see another module's
  # staged paths.
  contrib = ../../scripts/contrib;

  # Common AI prompt rules (shared between simple and complex prompts)
  aiPromptRules = ''
RULES:
- Start with lowercase verb (add, fix, refactor, update, etc.)
- No module name in message
- No feat(), fix(), or other type prefix
- Max 50 chars for title line
- PLAIN TEXT ONLY - no markdown, no code fences, no quotes
- Just output the message, nothing else'';

in
{
  # Check which modules have uncommitted changes
  commit-check = {
    type = "app";
    meta.description = "Check modules with uncommitted changes";
    program = toString (pkgs.writeShellScript "rivaas-commit-check" ''
      set -uo pipefail

      gum="${pkgs.gum}/bin/gum"
      git="${pkgs.git}/bin/git"
      export GIT="$git"
      export GUM="$gum"
      export FIND="${pkgs.findutils}/bin/find"
      # shellcheck source=../../scripts/contrib/lib.sh
      source ${contrib}/lib.sh
      require_repo_root || exit 1

      $gum style --foreground ${lib.colors.header} --bold --border rounded --padding "0 1" "Module Changes Status"
      echo ""

      modules=$(find_modules)

      if [ -z "$modules" ]; then
        $gum style --foreground ${lib.colors.info} "No modules found"
        exit 0
      fi

      has_changes=0
      clean=0

      for mod in $modules; do
        [ -z "$mod" ] && continue

        read -r staged unstaged untracked <<< "$(count_changes "$mod")"
        total=$((staged + unstaged + untracked))

        if [ "$total" -gt 0 ]; then
          $gum style --foreground ${lib.colors.accent3} --bold "● $mod"
          [ "$staged" -gt 0 ] && $gum style --foreground ${lib.colors.success} "  Staged: $staged file(s)"
          [ "$unstaged" -gt 0 ] && $gum style --foreground ${lib.colors.accent4} "  Modified: $unstaged file(s)"
          [ "$untracked" -gt 0 ] && $gum style --foreground ${lib.colors.accent1} "  Untracked: $untracked file(s)"
          has_changes=$((has_changes + 1))
          echo ""
        else
          clean=$((clean + 1))
        fi
      done

      # Summary
      $gum style --foreground ${lib.colors.header} --bold "Summary"
      [ $has_changes -gt 0 ] && $gum style --foreground ${lib.colors.accent3} "  ● $has_changes module(s) with uncommitted changes"
      [ $clean -gt 0 ] && $gum style --foreground ${lib.colors.success} "  ✓ $clean module(s) with nothing to commit"

      check_outside_changes "$modules"
    '');
  };

  # Interactive commit tool with AI-generated messages
  commit = {
    type = "app";
    meta.description = "Interactive commit tool with AI-generated messages per module";
    program = toString (pkgs.writeShellScript "rivaas-commit" ''
      set -uo pipefail

      gum="${pkgs.gum}/bin/gum"
      git="${pkgs.git}/bin/git"
      export GIT="$git"
      export GUM="$gum"
      export JQ=${pkgs.jq}/bin/jq
      export FIND="${pkgs.findutils}/bin/find"
      export TIMEOUT=${pkgs.coreutils}/bin/timeout
      export CURSOR_AGENT="''${CURSOR_AGENT:-${pkgs.cursor-cli}/bin/cursor-agent}"
      export AI_TIMEOUT_SEC=${toString cfg.aiTimeoutSec}
      # shellcheck source=../../scripts/contrib/lib.sh
      source ${contrib}/lib.sh
      # shellcheck source=../../scripts/contrib/ai.sh
      source ${contrib}/ai.sh
      require_repo_root || exit 1
      ${lib.moduleHelpers.shortenPrefixScript}

      ai_ready=0
      if cursor_agent_ensure_login; then
        ai_ready=1
      else
        $gum style --foreground ${lib.colors.accent4} "''${AI_ERROR:-Cursor Agent is not available.}"
        $gum style --faint "  Workspace trust was not changed. Commit messages can be entered by hand."
        echo ""
      fi

      $gum style --foreground ${lib.colors.header} --bold --border rounded --padding "0 1" "Interactive Module Commit"
      echo ""

      plan_rc=0
      plan_mod=$(prepared_branch_module) || plan_rc=$?
      if [ "$plan_rc" -eq 2 ]; then
        exit 1
      fi

      if [ "$plan_rc" -eq 0 ]; then
        branch=$($git rev-parse --abbrev-ref HEAD)
        $gum style --foreground ${lib.colors.header} --bold "Module: $plan_mod"
        $gum style --foreground ${lib.colors.info} "Branch: $branch"
        read -r staged unstaged untracked <<< "$(count_changes "$plan_mod")"
        total=$((staged + unstaged + untracked))
        if [ "$total" -eq 0 ]; then
          $gum style --foreground ${lib.colors.info} "Nothing to commit in $plan_mod on $branch."
          exit 0
        fi
        if ! selection_is_safe "$plan_mod"; then
          $gum style --foreground ${lib.colors.error} "Refusing to commit $plan_mod"
          $gum style --faint "  A rename crosses module boundaries. Commit both paths in one commit, or keep the move inside one module."
          exit 1
        fi
        selected="$plan_mod"
      else
      modules=$(find_modules)

      if [ -z "$modules" ]; then
        $gum style --foreground ${lib.colors.info} "No modules found"
        exit 0
      fi

      # Find modules with changes
      modules_with_changes=""
      for mod in $modules; do
        [ -z "$mod" ] && continue

        read -r staged unstaged untracked <<< "$(count_changes "$mod")"
        total=$((staged + unstaged + untracked))

        [ "$total" -gt 0 ] && modules_with_changes="$modules_with_changes"$'\n'"$mod"
      done

      modules_with_changes=$(echo "$modules_with_changes" | sed '/^$/d')

      if [ -z "$modules_with_changes" ]; then
        $gum style --foreground ${lib.colors.info} "Nothing to commit"

        if check_outside_changes "$modules"; then
          $gum style --faint "  Use 'git status' to see all changes"
        fi
        exit 0
      fi

      # Display modules with changes as a table
      $gum style --foreground ${lib.colors.info} "Modules with uncommitted changes:"
      echo ""

      table_data="Module,Staged,Modified,Untracked"
      while IFS= read -r mod; do
        [ -z "$mod" ] && continue
        read -r staged unstaged untracked <<< "$(count_changes "$mod")"
        table_data="$table_data"$'\n'"$mod,$staged,$unstaged,$untracked"
      done <<< "$modules_with_changes"

      echo "$table_data" | $gum table --print --border.foreground ${lib.colors.accent1}
      echo ""

      if [ "''${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
        selected=$(printf '%s\n' "''${RIVAAS_MODULES:-}" | tr ' ' '\n' | sed '/^$/d')
        if [ -z "$selected" ]; then
          $gum style --foreground ${lib.colors.error} "Set RIVAAS_MODULES to the modules to commit."
          exit 1
        fi
      else
      # Multi-select modules to commit (pipe newline-separated list to gum choose)
      $gum style --faint "Use Space to select, Enter to confirm"
      
      selected=$(echo "$modules_with_changes" | $gum choose --no-limit --header "Select modules to commit:")
      fi
      
      if [ -z "$selected" ]; then
        $gum style --foreground ${lib.colors.info} "No modules selected"
        exit 0
      fi
      fi

      # Count selected modules for progress indicator
      total_selected=$(echo "$selected" | wc -l)

      current_idx=0
      committed_count=0

      # Read all selected modules into an array first (avoids stdin issues in loop)
      readarray -t selected_modules <<< "$selected"

      # Process each selected module
      for mod in "''${selected_modules[@]}"; do
        [ -z "$mod" ] && continue
        current_idx=$((current_idx + 1))

        display_name="$mod"

        echo ""
        $gum style --foreground ${lib.colors.header} --bold --border rounded --padding "0 1" "[$current_idx/$total_selected] $display_name"

        # Paths come from module ownership. Examples and benchmarks belong to
        # the parent. An independent nested module stays in its own commit.
        $gum style --foreground ${lib.colors.info} "Changed files:"
        mapfile -d ''' change_paths < <(list_module_paths "$mod")
        if [ ''${#change_paths[@]} -eq 0 ]; then
          $gum style --foreground ${lib.colors.info} "No files to commit in $display_name"
          continue
        fi
        if ! selection_is_safe "$mod"; then
          $gum style --foreground ${lib.colors.error} "Refusing to commit $display_name"
          $gum style --faint "  A rename crosses module boundaries. Commit both paths in one commit, or keep the move inside one module."
          continue
        fi
        print_module_changes "$mod"
        echo ""

        # Diff against HEAD without staging, so cancelling leaves the index alone.
        diff_limit=${toString cfg.diffTruncateBytes}
        diff_content=$(module_diff_text "$mod" "$diff_limit" || true)
        diff_full_size=''${RIVAAS_DIFF_FULL_SIZE:-0}
        if [ "''${RIVAAS_DIFF_TRUNCATED:-0}" -eq 1 ]; then
          $gum style --foreground ${lib.colors.accent4} "  The diff below is a partial sample ($((diff_limit / 1024))KB of $(($diff_full_size / 1024))KB). It is not the complete change."
          diff_content="$diff_content"$'\n\n'"The text above is the first ''${diff_limit} bytes of a ''${diff_full_size} byte diff. The rest was omitted. This is not the complete change."
        fi

        file_count=''${#change_paths[@]}

        if [ "''${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
          commit_prefix=$(shorten_prefix "$mod")
          message="''${RIVAAS_MESSAGE:-$commit_prefix: update}"
        else
        if [ "$ai_ready" -eq 1 ]; then
          $gum style --foreground ${lib.colors.info} "Generating commit message with AI..."
        fi

        if [ "$file_count" -gt ${toString cfg.complexChangeThreshold} ]; then
          # Complex change: generate title + body
          prompt="Write a git commit message for this diff.

OUTPUT FORMAT (plain text, NO markdown):
<title line: max 50 chars, lowercase verb>

- bullet point 1
- bullet point 2

EXAMPLE OUTPUT:
refactor error handling across handlers

- update middleware error types
- fix inconsistent error messages

${aiPromptRules}
- 2-3 bullet points describing changes

Diff:
$diff_content"

          prompt_file=$(mktemp)
          printf '%s\n' "$prompt" > "$prompt_file"
          if [ "$ai_ready" -eq 1 ] && raw_output=$(cursor_agent_text "$prompt_file"); then
            rm -f "$prompt_file"
            raw_output=$(echo "$raw_output" | strip_markdown)
            ai_title=$(echo "$raw_output" | sed '/^[[:space:]]*$/d' | head -1)
            ai_body=$(echo "$raw_output" | sed '1,/^[[:space:]]*$/d' | sed '/^[[:space:]]*$/d')
          else
            rm -f "$prompt_file"
            ai_title=""
            ai_body=""
          fi

          if [ -z "$ai_title" ]; then
            ai_title="update $mod"
            ai_body=""
            $gum style --foreground ${lib.colors.accent4} "  (AI generation failed or timed out, using default)"
            [ -n "''${AI_ERROR:-}" ] && printf '%s\n' "$AI_ERROR" >&2
          fi

          ai_title=$(clean_ai_output "$ai_title")

          commit_prefix=$(shorten_prefix "$mod")
          ai_message_with_prefix="$commit_prefix: $ai_title"
          [ -n "$ai_body" ] && ai_message_with_prefix="$ai_message_with_prefix

$ai_body"

          $gum style --foreground ${lib.colors.info} "Edit commit message (Ctrl+D to save, Esc to cancel):"
          message=$($gum write --width ${toString cfg.editorWidth} --height ${toString cfg.editorHeight} --value "$ai_message_with_prefix" </dev/tty)
        else
          # Simple change: title only
          prompt="Write a git commit message title (max 50 chars).

EXAMPLE OUTPUT:
format imports and remove unused

${aiPromptRules}

Diff:
$diff_content"

          prompt_file=$(mktemp)
          printf '%s\n' "$prompt" > "$prompt_file"
          if [ "$ai_ready" -eq 1 ] && raw_output=$(cursor_agent_text "$prompt_file"); then
            rm -f "$prompt_file"
            ai_message=$(echo "$raw_output" | strip_markdown | sed '/^[[:space:]]*$/d' | head -1)
          else
            rm -f "$prompt_file"
            ai_message=""
          fi

          if [ -z "$ai_message" ]; then
            ai_message="update $mod"
            $gum style --foreground ${lib.colors.accent4} "  (AI generation failed or timed out, using default)"
            [ -n "''${AI_ERROR:-}" ] && printf '%s\n' "$AI_ERROR" >&2
          fi

          ai_message=$(clean_ai_output "$ai_message")
          commit_prefix=$(shorten_prefix "$mod")
          ai_message_with_prefix="$commit_prefix: $ai_message"

          $gum style --foreground ${lib.colors.info} "Edit commit message:"
          message=$($gum input --width ${toString cfg.inputWidth} --value "$ai_message_with_prefix" </dev/tty)
        fi
        fi

        if [ -z "$message" ]; then
          # Nothing was staged yet, so the index is unchanged.
          $gum style --foreground ${lib.colors.info} "Skipping $display_name (no message)"
          continue
        fi

        # Use the message as-is (prefix already included or user modified it)
        final_message="$message"

        # Show preview (handle multi-line messages nicely)
        echo ""
        if [[ "$final_message" == *$'\n'* ]]; then
          # Multi-line: show title and indicate body exists
          first_line=$(echo "$final_message" | head -1)
          body_lines=$(echo "$final_message" | tail -n +2 | grep -c . || echo 0)
          $gum style --foreground ${lib.colors.accent2} "Commit: $first_line"
          [ "$body_lines" -gt 0 ] && $gum style --faint "  (+$body_lines more lines in body)"
        else
          $gum style --foreground ${lib.colors.accent2} "Commit: $final_message"
        fi
        echo ""

        commit_now=0
        if [ "''${RIVAAS_NONINTERACTIVE:-}" = 1 ]; then
          if [ "''${RIVAAS_CONFIRM:-}" = 1 ]; then
            commit_now=1
          fi
        elif $gum confirm "Commit?" </dev/tty; then
          commit_now=1
        fi
        if [ "$commit_now" -eq 1 ]; then
          # commit_paths uses git commit --only, so staged files from other
          # modules stay staged and are not part of this commit.
          commit_msg_file=$(mktemp)
          printf '%s\n' "$final_message" > "$commit_msg_file"
          if commit_paths "$commit_msg_file" "''${change_paths[@]}"; then
            rm -f "$commit_msg_file"
            $gum style --foreground ${lib.colors.success} "✓ Committed: $display_name"
            committed_count=$((committed_count + 1))
          else
            rm -f "$commit_msg_file"
            $gum style --foreground ${lib.colors.error} "✗ Failed to commit $display_name"
          fi
        else
          $gum style --foreground ${lib.colors.info} "Skipped $display_name"
        fi
      done

      # Summary
      echo ""
      $gum style --foreground ${lib.colors.header} --bold --border rounded --padding "0 1" "Summary"
      if [ $committed_count -gt 0 ]; then
        $gum style --foreground ${lib.colors.success} "✓ Created $committed_count commit(s)"
        echo ""
        $gum style --faint "Recent commits:"
        $git log --oneline -n "$committed_count" | while read -r line; do
          $gum style --faint "  $line"
        done
      else
        $gum style --foreground ${lib.colors.info} "No commits were created"
      fi
    '');
  };
}
