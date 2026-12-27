{
  lib,
  stdenv,
  applyPatches,
  fetchFromGitHub,
  cmake,
  ninja,
  python3,
  cpm-cmake,
  apple-sdk_26,
}:

let
  rev = "b5680e33d7dca891667adea0b4c35ffe905d1a66";

  spirv-cross = applyPatches {
    name = "spirv-cross-utm-vee";
    src = fetchFromGitHub {
      owner = "utmapp";
      repo = "SPIRV-Cross";
      rev = "84173e8d2ba913b65276062d90e8c19dcbc0136d";
      hash = "sha256-IDKZTwRsZbJzQjSkuaeLhbWmP5EGUoEvmJT/7n/ELII=";
    };
    patches = [
      ../scripts/patches/spirv-cross-utm-msl-robust-access.patch
      ../scripts/patches/spirv-cross-msl-int64-atomic-min-max.patch
      ../scripts/patches/spirv-cross-copy-object-access-chain.patch
      ../scripts/patches/spirv-cross-msl-color-depth-images.patch
      ../scripts/patches/spirv-cross-msl-workgroup-zero-init.patch
      ../scripts/patches/spirv-cross-msl-single-exit-loops.patch
      ../scripts/patches/spirv-cross-msl-draw-index.patch
      ../scripts/patches/spirv-cross-msl-buffer-offset-wrap.patch
      ../scripts/patches/spirv-cross-msl-coherent-access.patch
    ];
  };

  spirv-headers = fetchFromGitHub {
    owner = "KhronosGroup";
    repo = "SPIRV-Headers";
    rev = "b824a462d4256d720bebb40e78b9eb8f78bbb305";
    hash = "sha256-HjJjMuqTrYv5LUOWcexzPHb8nhOT4duooDAhDsd44Zo=";
  };

  spirv-tools = fetchFromGitHub {
    owner = "KhronosGroup";
    repo = "SPIRV-Tools";
    rev = "262bdab48146c937467f826699a40da0fdfc0f1a";
    hash = "sha256-H+t7ZH4SB+XgWTLj9XaJWZwAWk8M2QeC98Zi5ay8PBc=";
  };

  vulkan-headers = fetchFromGitHub {
    owner = "KhronosGroup";
    repo = "Vulkan-Headers";
    rev = "6aefb8eb95c8e170d0805fd0f2d02832ec1e099a";
    hash = "sha256-yuINyOugmlb4o6akLAMU9t3R2ArK9ddbuUZPyKOl56s=";
  };

  cereal = fetchFromGitHub {
    owner = "USCiLab";
    repo = "cereal";
    rev = "a56bad8bbb770ee266e930c95d37fff2a5be7fea";
    hash = "sha256-Q2/W74G5DYvgjPpzPRDWcWdqmEVyaY9wZaoMlfvfOnM=";
  };
in
stdenv.mkDerivation {
  pname = "moltenvk";
  version = "1.4.2-utm-vee";

  src = fetchFromGitHub {
    owner = "utmapp";
    repo = "MoltenVK";
    inherit rev;
    hash = "sha256-bxfNXoP+6A1Chg80HawQdqIKLftuQNrC0pC0bC4v6fs=";
  };

  patches = [
    ../scripts/patches/moltenvk-utm-deferred-release.patch
    ../scripts/patches/moltenvk-int64-atomic-min-max.patch
    ../scripts/patches/moltenvk-draw-indirect-count.patch
    ../scripts/patches/moltenvk-depth-clip-enable.patch
    ../scripts/patches/moltenvk-compile-as-msl30-first.patch
    ../scripts/patches/moltenvk-indirect-count-before-render-pass.patch
    ../scripts/patches/moltenvk-rebind-descriptor-sets.patch
    ../scripts/patches/moltenvk-dispatch-indirect-barrier.patch
    ../scripts/patches/moltenvk-dispatch-indirect-limit.patch
    ../scripts/patches/moltenvk-retry-compute-without-optimizer.patch
    ../scripts/patches/moltenvk-pipeline-cache-format.patch
    ../scripts/patches/moltenvk-draw-index.patch
    ../scripts/patches/moltenvk-mipmapped-texture-atomics.patch
  ];

  postPatch = ''
    echo 'include("${cpm-cmake}/share/cpm/CPM.cmake")' > cmake/recipes/CPM.cmake

    substituteInPlace MoltenVK/CMakeLists.txt \
      --replace-fail 'find_package(Git)' "" \
      --replace-fail 'if(GIT_FOUND)' 'if(TRUE)' \
      --replace-fail "\''${GIT_EXECUTABLE} rev-parse --short HEAD" "\''${CMAKE_COMMAND} -E echo ${rev}"
  '';

  passthru.bundled = {
    inherit
      cereal
      spirv-cross
      spirv-headers
      spirv-tools
      vulkan-headers
      ;
  };

  strictDeps = true;

  nativeBuildInputs = [
    cmake
    ninja
    python3
  ];

  buildInputs = [ apple-sdk_26 ];

  env.NIX_CFLAGS_COMPILE = "-Wno-error=unguarded-availability -Wno-error=unguarded-availability-new";

  cmakeFlags = [
    (lib.cmakeFeature "CPM_SOURCE_CACHE" "/tmp/unused")
    (lib.cmakeFeature "CPM_SPIRV-Cross_SOURCE" "${spirv-cross}")
    (lib.cmakeFeature "CPM_SPIRV-Headers_SOURCE" "${spirv-headers}")
    (lib.cmakeFeature "CPM_SPIRV-Tools_SOURCE" "${spirv-tools}")
    (lib.cmakeFeature "CPM_Vulkan-Headers_SOURCE" "${vulkan-headers}")
    (lib.cmakeFeature "CPM_cereal_SOURCE" "${cereal}")
    (lib.cmakeBool "SPIRV_SKIP_EXECUTABLES" true)
    (lib.cmakeBool "SPIRV_SKIP_TESTS" true)
    (lib.cmakeBool "SPIRV_WERROR" false)
  ];

  postInstall = ''
    rm -r "$out/lib/pkgconfig"
    ln -s libMoltenVK.dylib "$out/lib/libvulkan.1.dylib"
  '';

  meta = {
    description = "UTM's MoltenVK with vee's patches";
    homepage = "https://github.com/utmapp/MoltenVK";
    license = lib.licenses.asl20;
    platforms = [ "aarch64-darwin" ];
  };
}
