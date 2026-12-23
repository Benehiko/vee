{
  lib,
  stdenv,
  fetchFromGitHub,
  meson,
  ninja,
  pkg-config,
  python3,
  angle-source,
}:

stdenv.mkDerivation {
  pname = "libepoxy";
  version = "1.5.11-unstable-2026-01-01";

  src = fetchFromGitHub {
    owner = "anholt";
    repo = "libepoxy";
    rev = "1b6d7db184bb1a0d9af0e200e06a0331028eaaae";
    hash = "sha256-so6HfH12qn+wf1jkd2ny8eVUiLjHRaXvPW1WtTMwtxQ=";
  };

  patches = [ ../scripts/patches/libepoxy-macos-egl.patch ];

  postPatch = ''
    patchShebangs src/*.py
  '';

  strictDeps = true;

  nativeBuildInputs = [
    meson
    ninja
    pkg-config
    python3
  ];

  mesonBuildType = "release";

  mesonFlags = [
    "-Degl=yes"
    "-Dglx=no"
    "-Dx11=false"
    "-Dtests=false"
  ];

  env.NIX_CFLAGS_COMPILE = "-I${angle-source}/include";

  meta = {
    description = "OpenGL function loader, with EGL on macOS";
    homepage = "https://github.com/anholt/libepoxy";
    license = lib.licenses.mit;
    platforms = [ "aarch64-darwin" ];
  };
}
