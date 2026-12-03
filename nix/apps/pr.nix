# Pull request app: one issue, one branch, one pull request.
# Each selected module gets its own commit. Releases stay in nix/apps/release.nix.
# The standalone commit tool stays in nix/apps/commit.nix.
{ pkgs, lib }:

let
  contrib = ../../scripts/contrib;
in
{
  pr = {
    type = "app";
    meta.description = "Create one pull request for a GitHub issue";
    program = toString (pkgs.writeShellScript "rivaas-pr" ''
      set -uo pipefail
      export GIT=${pkgs.git}/bin/git
      export GH=${pkgs.gh}/bin/gh
      export GUM=${pkgs.gum}/bin/gum
      export JQ=${pkgs.jq}/bin/jq
      export FIND=${pkgs.findutils}/bin/find
      export GO=${pkgs.go}/bin/go
      export TSORT=${pkgs.coreutils}/bin/tsort
      export TIMEOUT=${pkgs.coreutils}/bin/timeout
      export SHA256SUM=${pkgs.coreutils}/bin/sha256sum
      export AI_TIMEOUT_SEC=90
      if [ -n "''${CURSOR_AGENT:-}" ]; then
        export CURSOR_AGENT
      elif [ -x ${pkgs.cursor-cli}/bin/cursor-agent ]; then
        export CURSOR_AGENT=${pkgs.cursor-cli}/bin/cursor-agent
      fi
      exec ${pkgs.bash}/bin/bash ${contrib}/pr.sh "$@"
    '');
  };
}
