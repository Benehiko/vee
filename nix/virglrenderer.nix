{
  lib,
  stdenv,
  fetchFromGitHub,
  meson,
  ninja,
  pkg-config,
  python3,
  apple-sdk_26,
  angle-source,
  libepoxy,
}:

stdenv.mkDerivation {
  pname = "virglrenderer";
  version = "1.3.0-utm-vee";

  src = fetchFromGitHub {
    owner = "utmapp";
    repo = "virglrenderer";
    rev = "dd0652b13e589c4c124ea79123a3adcd85173f4f";
    hash = "sha256-aeG65V8KwSsy2dnxJ87f6dAXHBzmJNBXNoSEsumgpqg=";
  };

  patches = [
    ../scripts/patches/virglrenderer-utm-resource-lookup-race.patch
    ../scripts/patches/virglrenderer-keep-failed-pipelines.patch
    ../scripts/patches/virglrenderer-qos-boost.patch
    ../scripts/patches/virglrenderer-pipeline-threads.patch
    ../scripts/patches/virglrenderer-ring-idle-recheck.patch
  ];

  strictDeps = true;

  nativeBuildInputs = [
    meson
    ninja
    pkg-config
    (python3.withPackages (python: [ python.pyyaml ]))
  ];

  buildInputs = [
    apple-sdk_26
    libepoxy
  ];

  mesonBuildType = "release";

  mesonFlags = [
    "-Ddrm-renderers=[]"
    "-Dvenus=true"
    "-Dcheck-gl-errors=false"
    "-Drender-server-mode=process"
    "-Drender-server-worker=process"
    "-Dtests=false"
    "-Dvideo=false"
    "-Dtracing=none"
  ];

  env.NIX_CFLAGS_COMPILE = "-I${angle-source}/include";

  meta = {
    description = "virglrenderer with Venus on macOS and vee's patches";
    homepage = "https://github.com/utmapp/virglrenderer";
    license = lib.licenses.mit;
    platforms = [ "aarch64-darwin" ];
  };
}
