# Forge. Git, gh, and go are prefixed onto PATH. The wrapper does not replace
# the rest of the environment, so SSH, signing, and hooks keep working.
{ pkgs, lib }:
pkgs.buildGoModule {
  pname = "forge";
  version = "0.0.0";
  src = ../tools/forge;
  vendorHash = "sha256-y8yGFwn/0vgHHIJ+URKBgJPOOW0FR/l1x31PJellbtA=";
  # The wrapper puts go on PATH for tidy and module download.
  allowGoReference = true;
  nativeBuildInputs = [ pkgs.makeWrapper ];
  nativeCheckInputs = [ pkgs.git ];
  postInstall = ''
    wrapProgram $out/bin/forge \
      --prefix PATH : ${lib.makeBinPath [ pkgs.git pkgs.gh pkgs.go ]}
  '';
  meta.description = "Commit selected module changes and publish a release";
}
