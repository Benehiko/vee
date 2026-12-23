{
  lib,
  stdenvNoCC,
  darwin,
  angle,
  moltenvk,
  qemu,
  virglrenderer,
}:

stdenvNoCC.mkDerivation {
  pname = "vee-qemu-bundle";
  inherit (qemu) version;

  dontUnpack = true;
  dontFixup = true;

  nativeBuildInputs = [
    darwin.cctools
    darwin.sigtool
  ];

  buildPhase = ''
    runHook preBuild

    root=$PWD/bundle
    mkdir -p "$root"/{bin,lib,libexec,share/vulkan/icd.d}

    cp ${qemu}/bin/qemu-system-aarch64 "$root/bin/"
    cp ${virglrenderer}/libexec/virgl_render_server "$root/libexec/"
    cp -R ${qemu}/share/qemu "$root/share/qemu"
    cp ${angle}/lib/libEGL.dylib ${angle}/lib/libGLESv2.dylib "$root/lib/"
    cp -L ${moltenvk}/lib/libMoltenVK.dylib "$root/lib/libMoltenVK.dylib"
    ln -s libMoltenVK.dylib "$root/lib/libvulkan.1.dylib"
    chmod -R u+w "$root"

    cat > "$root/share/vulkan/icd.d/MoltenVK_icd.json" <<'EOF'
    { "file_format_version": "1.0.0", "ICD": { "library_path": "../../../lib/libMoltenVK.dylib", "api_version": "1.2.0" } }
    EOF

    storeLibraries() {
      otool -L "$1" | tail -n +2 | awk '{print $1}' | grep '^/nix/store/' || true
    }

    declare -A origin
    relocate() {
      local file=$1 dep name
      case "$file" in
        *.dylib) install_name_tool -id "@loader_path/../lib/$(basename "$file")" "$file" ;;
      esac
      for dep in $(storeLibraries "$file"); do
        name=$(basename "$dep")
        if [ "''${origin[$name]:-$dep}" != "$dep" ]; then
          name=$(basename "$dep" .dylib)-$(basename "$(dirname "$(dirname "$dep")")" | cut -c1-8).dylib
        fi
        if [ ! -e "$root/lib/$name" ]; then
          origin[$name]=$dep
          cp -L "$dep" "$root/lib/$name"
          chmod u+w "$root/lib/$name"
          relocate "$root/lib/$name"
        fi
        install_name_tool -change "$dep" "@loader_path/../lib/$name" "$file"
      done
      for dep in $(otool -l "$file" | awk '/cmd LC_RPATH/ { r = 1 } r && $1 == "path" { print $2; r = 0 }' | grep '^/nix/store/' || true); do
        install_name_tool -delete_rpath "$dep" "$file"
      done
    }

    relocate "$root/bin/qemu-system-aarch64"
    relocate "$root/libexec/virgl_render_server"
    for library in libEGL libGLESv2 libMoltenVK; do
      relocate "$root/lib/$library.dylib"
    done

    find "$root/lib" -type f -name '*.dylib' -exec codesign --force --sign - {} \;
    codesign --force --sign - "$root/libexec/virgl_render_server"
    codesign --force --sign - --entitlements ${../internal/qemubin/qemu-entitlements.plist} \
      "$root/bin/qemu-system-aarch64"

    runHook postBuild
  '';

  doCheck = true;

  checkPhase = ''
    runHook preCheck

    for file in "$root"/bin/* "$root"/libexec/* "$root"/lib/*.dylib; do
      if otool -l "$file" | grep -E '(name|path) /nix/store/'; then
        echo "$file still loads from the Nix store" >&2
        exit 1
      fi
    done
    "$root/bin/qemu-system-aarch64" --version
    "$root/bin/qemu-system-aarch64" -display help | grep cocoa
    test -s "$root/share/qemu/edk2-aarch64-code.fd"
    test -s "$root/share/qemu/edk2-arm-vars.fd"

    runHook postCheck
  '';

  installPhase = ''
    runHook preInstall
    mkdir -p "$out"
    tar --sort=name --mtime=@1 --owner=0 --group=0 --numeric-owner \
      -C "$root" -czf "$out/qemu-system-aarch64-darwin-arm64.tar.gz" bin lib libexec share
    runHook postInstall
  '';

  meta = {
    description = "The QEMU bundle that vee runs on macOS";
    license = lib.licenses.gpl2Plus;
    platforms = [ "aarch64-darwin" ];
  };
}
