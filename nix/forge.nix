# Forge commit command. Git and Cursor Agent are on PATH. The wrapper does not
# replace the rest of the environment, so an existing Cursor login still works.
{ pkgs, lib }:
pkgs.buildGoModule {
  pname = "forge";
  version = "0.0.0";
  src = ../tools/forge;
  vendorHash = "sha256-rciTTZqMxlWiVyur1Qf0xQPK7zH9pFIfbNd6hO4l0DU=";
  nativeBuildInputs = [ pkgs.makeWrapper ];
  nativeCheckInputs = [ pkgs.git ];
  postInstall = ''
    wrapProgram $out/bin/forge \
      --prefix PATH : ${lib.makeBinPath [ pkgs.git ]} \
      --suffix PATH : ${lib.makeBinPath [ pkgs.cursor-cli ]}
  '';
  meta.description = "Commit selected module changes";
}
