pkgs:

let
  angle-source = pkgs.callPackage ./angle-source.nix { };
  angle = pkgs.callPackage ./angle.nix { inherit angle-source; };
  libepoxy = pkgs.callPackage ./libepoxy.nix { inherit angle-source; };
  moltenvk = pkgs.callPackage ./moltenvk.nix { };
  virglrenderer = pkgs.callPackage ./virglrenderer.nix { inherit angle-source libepoxy; };
  qemu = pkgs.callPackage ./qemu.nix { inherit angle libepoxy virglrenderer; };
  legal = pkgs.callPackage ./licenses.nix { inherit angle moltenvk qemu; };
in
{
  inherit
    angle
    libepoxy
    moltenvk
    qemu
    virglrenderer
    ;
  bundle = pkgs.callPackage ./bundle.nix {
    inherit
      angle
      moltenvk
      qemu
      virglrenderer
      ;
    inherit (legal) licenses;
  };
  bundle-sources = legal.sources;
  play-log = pkgs.callPackage ./play-log.nix { };
}
