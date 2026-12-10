# commit-check stays a shell app. commit is an alias of forge commit.
{ pkgs, lib, forge }:

let
  # Shared with the PR tool. Module discovery for the check stays in lib.sh.
  contrib = ../../scripts/contrib;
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

  commit = {
    type = "app";
    meta.description = "Alias of forge commit";
    program = toString (pkgs.writeShellScript "rivaas-commit" ''
      exec ${forge}/bin/forge commit "$@"
    '');
  };
}
