# release is an alias of forge release.
{ pkgs, forge }:

{
  release = {
    type = "app";
    meta.description = "Alias of forge release";
    program = toString (pkgs.writeShellScript "rivaas-release" ''
      exec ${forge}/bin/forge release "$@"
    '');
  };
}
