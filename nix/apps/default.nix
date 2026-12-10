# Aggregates all flake apps
{ pkgs, lib, forge }:

let
  testing = import ./testing.nix { inherit pkgs lib; };
  quality = import ./quality.nix { inherit pkgs lib; };
  release = import ./release.nix { inherit pkgs forge; };
  examples = import ./examples.nix { inherit pkgs lib; };
  commit = import ./commit.nix { inherit pkgs lib forge; };
  pr = import ./pr.nix { inherit pkgs lib; };
  forgeApp = import ./forge.nix { inherit pkgs lib forge; };
in
  # Merge all app sets together
  testing // quality // release // examples // commit // pr // forgeApp
