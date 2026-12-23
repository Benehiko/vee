{
  lib,
  angle,
  gclient2nix,
  python3,
  angle-source,
}:

let
  deps = lib.mapAttrs' (
    path: dep:
    lib.nameValuePair "src/${path}" {
      fetcher = "fetchFromGitiles";
      args = dep // {
        name = "angle-dep-${lib.replaceStrings [ "/" "+" ] [ "-" "x" ] path}";
      };
    }
  ) (lib.importJSON ./angle-deps.json);
in
angle.overrideAttrs (old: {
  version = "0-unstable-2026-11-07";

  gclientDeps = gclient2nix.importGclientDeps (
    deps
    // {
      src = {
        fetcher = "fetchFromGitHub";
        args = {
          inherit (angle-source) owner repo rev;
          hash = angle-source.outputHash;
        };
      };
    }
  );

  patches = [ ];

  postPatch = old.postPatch + ''
    sed -i '/^check_includes_strict_exceptions = \[/,/^\]/d' .gn

    mkdir -p third_party/cpython3/host/bin
    ln -s ${lib.getExe python3} third_party/cpython3/host/bin/python3

    rustRevision=$(sed -n "s/^RUST_REVISION = '\([^']*\)'.*/\1/p" tools/rust/update_rust.py)
    rustSubRevision=$(sed -n 's/^RUST_SUB_REVISION = \([0-9]*\).*/\1/p' tools/rust/update_rust.py)
    mkdir -p third_party/rust-toolchain
    echo "rustc x ( $rustRevision-$rustSubRevision- y )" > third_party/rust-toolchain/VERSION
  '';

  gnFlags = lib.remove "use_custom_libcxx=true" old.gnFlags ++ [
    "use_custom_libcxx=false"
    "symbol_level=0"
    "angle_build_all=false"
    "angle_enable_abseil=false"
    "angle_enable_gl=false"
    "angle_enable_metal=true"
    "angle_enable_null=false"
    "angle_enable_perfetto=false"
    "angle_enable_vulkan=true"
    "angle_has_frame_capture=false"
    "clang_version=\"21\""
    "use_siso=false"
  ];

  preBuild = ''
    find . -name '*.ninja' -exec sed -i \
      -e 's/ -fdiagnostics-show-inlining-chain//g' \
      -e 's/ -fno-lifetime-dse//g' \
      -e 's/ -Wl,--read-workers=[0-9]*//g' \
      -e 's/ -fsanitize-ignore-for-ubsan-feature=[^ ]*//g' \
      -e 's/ -Xclang -add-plugin -Xclang [^ ]*//g' \
      -e 's/ -Xclang -plugin-arg-[^ ]* -Xclang [^ ]*//g' {} +
  '';

  ninjaFlags = [
    "libEGL"
    "libGLESv2"
  ];

  installPhase = ''
    runHook preInstall
    install -m755 -D -t "$out/lib" libEGL.dylib libGLESv2.dylib
    cp -r ../../include "$out/include"
    runHook postInstall
  '';

  postFixup = "";
})
