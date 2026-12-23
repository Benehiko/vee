{
  lib,
  stdenvNoCC,
  darwin,
  angle,
  licenses,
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
        case "$dep" in
          /nix/store/*-libiconv-1[0-9][0-9].*/* | /nix/store/*-libresolv-*/*)
            install_name_tool -change "$dep" "/usr/lib/$name" "$file"
            continue
            ;;
        esac
        if [ "''${origin[$name]:-$dep}" != "$dep" ]; then
          echo "two libraries are called $name: $dep and ''${origin[$name]}" >&2
          exit 1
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

    cp -R ${licenses}/licenses "$root/share/licenses"
    chmod -R u+w "$root/share/licenses"

    : > shipped
    for dep in "''${origin[@]}"; do
      path=$(echo "$dep" | cut -d/ -f1-4)
      component=$(awk -F'\t' -v path="$path" '$2 == path { print $1; exit }' ${licenses}/outputs.tsv)
      if [ -z "$component" ]; then
        echo "$dep has no entry in nix/licenses.nix" >&2
        exit 1
      fi
      echo "$component" >> shipped
    done
    unused=$(cut -f1 ${licenses}/outputs.tsv | sort -u | grep -vx MoltenVK | grep -vxFf shipped || true)
    if [ -n "$unused" ]; then
      echo "nix/licenses.nix lists libraries that are not in the bundle:" $unused >&2
      exit 1
    fi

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
    "$root/bin/qemu-system-aarch64" -machine virt -device help | grep '"usb-host"'
    "$root/bin/qemu-system-aarch64" -machine virt -device help | grep '"virtio-gpu-gl-pci"'
    if [ -e "$root/lib/libcrypto.3.dylib" ]; then
      echo "OpenSSL must not be linked into QEMU, which is GPL-2.0-only" >&2
      exit 1
    fi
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
