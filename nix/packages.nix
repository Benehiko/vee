pkgs:

let
  angle-source = pkgs.callPackage ./angle-source.nix { };
  angle = pkgs.callPackage ./angle.nix { inherit angle-source; };
  libepoxy = pkgs.callPackage ./libepoxy.nix { inherit angle-source; };
in
{
  inherit angle libepoxy;
  moltenvk = pkgs.callPackage ./moltenvk.nix { };
  play-log = pkgs.callPackage ./play-log.nix { };
  virglrenderer = pkgs.callPackage ./virglrenderer.nix { inherit angle-source libepoxy; };
}
