# Forge apps. tools/forge stays outside go.work and outside public module
# discovery. These checks run with GOWORK=off against that module alone.
{ pkgs, lib, forge }:

{
  forge = {
    type = "app";
    meta.description = "Commit selected module changes";
    program = "${forge}/bin/forge";
  };

  # Format, tidy, lint, and test tools/forge. Does not touch Rivaas coverage.
  forge-check = {
    type = "app";
    meta.description = "Format, tidy, lint, and test tools/forge";
    program = toString (pkgs.writeShellScript "rivaas-forge-check" ''
      set -euo pipefail

      gum="${pkgs.gum}/bin/gum"
      go="${pkgs.go}/bin/go"
      lint="${pkgs.golangci-lint}/bin/golangci-lint"
      root=$(${pkgs.git}/bin/git rev-parse --show-toplevel)
      cd "$root/tools/forge"
      export GOWORK=off

      $gum style --foreground ${lib.colors.header} --bold --border rounded --padding "0 1" "Forge checks"
      echo ""

      if ! $gum spin --spinner dot --title "Checking format..." --show-error -- \
        $lint fmt --diff --config "$root/.golangci.yaml" ./...; then
        $gum style --foreground ${lib.colors.error} --bold "✗ Forge needs formatting - run: (cd tools/forge && GOWORK=off golangci-lint fmt --config ../../.golangci.yaml ./...)"
        exit 1
      fi
      $gum style --foreground ${lib.colors.success} "✓ Format"

      before=$(${pkgs.git}/bin/git status --porcelain -- .)
      $gum spin --spinner dot --title "Running go mod tidy..." --show-error -- $go mod tidy
      after=$(${pkgs.git}/bin/git status --porcelain -- .)
      if [ "$before" != "$after" ]; then
        $gum style --foreground ${lib.colors.error} --bold "✗ go.mod or go.sum changed - commit the tidy result"
        ${pkgs.git}/bin/git --no-pager diff -- .
        exit 1
      fi
      $gum style --foreground ${lib.colors.success} "✓ Tidy"

      if ! $gum spin --spinner dot --title "Running linter..." --show-error -- \
        $lint run --config "$root/.golangci.yaml" ./...; then
        $gum style --foreground ${lib.colors.error} --bold "✗ Forge lint failed"
        exit 1
      fi
      $gum style --foreground ${lib.colors.success} "✓ Lint"

      if ! $gum spin --spinner dot --title "Running tests..." --show-error -- \
        $go test ./...; then
        $gum style --foreground ${lib.colors.error} --bold "✗ Forge tests failed"
        exit 1
      fi
      $gum style --foreground ${lib.colors.success} --bold "✓ Forge checks passed"
    '');
  };
}
