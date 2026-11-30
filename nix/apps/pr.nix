# Pull request app: prepare a module branch and open GitHub pull requests.
# Commit messages stay in nix/apps/commit.nix. Releases stay in nix/apps/release.nix.
{ pkgs, lib }:

let
  contrib = ../../scripts/contrib;
in
{
  pr = {
    type = "app";
    meta.description = "Prepare, create, and check pull requests";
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
