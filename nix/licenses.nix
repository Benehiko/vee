{
  lib,
  stdenvNoCC,
  writeText,
  jq,
  angle,
  moltenvk,
  qemu,
}:

let
  bundled = [
    "capstone"
    "curl"
    "dtc"
    "gettext"
    "glib"
    "gmp-with-cxx"
    "gnutls"
    "libepoxy"
    "libffi"
    "libiconv"
    "libidn2"
    "libjpeg-turbo"
    "libpng-apng"
    "libpsl"
    "libslirp"
    "libtasn1"
    "libunistring"
    "libusb"
    "ncurses"
    "nettle"
    "nghttp2"
    "p11-kit"
    "pcre2"
    "pixman"
    "virglrenderer"
    "zlib"
    "zstd"
  ];

  item = drv: {
    key = builtins.unsafeDiscardStringContext drv.drvPath;
    inherit drv;
  };

  closure = map (entry: entry.drv) (
    builtins.genericClosure {
      startSet = [ (item qemu) ];
      operator =
        { drv, ... }:
        map item (
          lib.filter lib.isDerivation (
            lib.flatten ((drv.buildInputs or [ ]) ++ (drv.propagatedBuildInputs or [ ]))
          )
        );
    }
  );

  fromSystem = drv: drv.pname == "libiconv" && lib.versionAtLeast drv.version "100";

  libraries = lib.filter (
    drv: lib.elem (drv.pname or "") bundled && !(fromSystem drv)
  ) closure;

  licenseName =
    license:
    if lib.isList license then
      lib.concatMapStringsSep ", " licenseName license
    else if lib.isAttrs license then
      license.spdxId or license.shortName or license.fullName or "see the license files"
    else
      toString license;

  sourceUrl =
    drv:
    let
      url = drv.src.url or (lib.head (drv.src.urls or [ "" ]));
    in
    if lib.hasPrefix "http" url then url else drv.meta.homepage or url;

  component = drv: {
    name = drv.pname;
    inherit (drv) version;
    license = licenseName (drv.meta.license or "see the license files");
    url = sourceUrl drv;
    src = "${drv.src}";
    patches = map (patch: "${patch}") (drv.patches or [ ]);
    outputs = map (output: builtins.unsafeDiscardStringContext drv.${output}.outPath) drv.outputs;
  };

  part = name: src: license: {
    name = "MoltenVK/${name}";
    version = src.rev or src.src.rev;
    inherit license;
    url = src.url or src.src.url;
    src = "${src.src or src}";
    patches = map (patch: "${patch}") (src.patches or [ ]);
    outputs = [ ];
  };

  components =
    map component libraries
    ++ [
      (component moltenvk // { name = "MoltenVK"; })
      (part "SPIRV-Cross" moltenvk.bundled.spirv-cross "Apache-2.0")
      (part "SPIRV-Headers" moltenvk.bundled.spirv-headers "MIT")
      (part "SPIRV-Tools" moltenvk.bundled.spirv-tools "Apache-2.0")
      (part "Vulkan-Headers" moltenvk.bundled.vulkan-headers "Apache-2.0 OR MIT")
      (part "cereal" moltenvk.bundled.cereal "BSD-3-Clause")
    ];

  manifest = writeText "bundle-components.json" (builtins.toJSON components);

  qemuPatches = map (patch: "${patch}") qemu.patches;

  common = {
    inherit (qemu) version;
    dontUnpack = true;
    dontFixup = true;
    nativeBuildInputs = [ jq ];
  };
in
{
  licenses = stdenvNoCC.mkDerivation (
    common
    // {
      pname = "vee-qemu-bundle-licenses";

      buildPhase = ''
        runHook preBuild

        licenseFiles() {
          find -L "$1" -maxdepth 1 -type f |
            grep -iE '/((licen[cs]e|copying|copyright|notice|patents|unlicense)[^/]*|(a?gpl|lgpl|mit|bsd|apache|mpl|isc)([-._0-9][^/]*)?)$' || true
        }

        collect() {
          local from=$1 to=$2 file
          mkdir -p "$to"
          while read -r file; do
            if [ -n "$file" ]; then cp -L "$file" "$to/"; fi
          done < <(licenseFiles "$from")
          if [ -d "$from/LICENSES" ]; then
            mkdir -p "$to/LICENSES"
            cp -RL "$from/LICENSES/." "$to/LICENSES/"
          fi
          chmod -R u+w "$to"
        }

        openSource() {
          if [ -d "$1" ]; then
            tree=$1
          else
            tree=$PWD/tree
            rm -rf "$tree"
            mkdir "$tree"
            tar -xf "$1" -C "$tree" --strip-components=1
          fi
        }

        root=$PWD/licenses
        mkdir -p "$root"
        missing=

        while IFS=$'\t' read -r name src; do
          openSource "$src"
          collect "$tree" "$root/$name"
          if [ "$name" = gettext ]; then
            collect "$tree/gettext-runtime/intl" "$root/$name/libintl"
          fi
          if [ -z "$(find "$root/$name" -type f)" ]; then
            for sub in "$tree"/*/; do collect "$sub" "$root/$name"; done
          fi
          if [ -z "$(find "$root/$name" -type f)" ]; then missing="$missing $name"; fi
        done < <(jq -r '.[] | [.name, .src] | @tsv' ${manifest})

        while IFS=$'\t' read -r name patch; do
          mkdir -p "$root/$name/patches"
          cp "$patch" "$root/$name/patches/$(basename "$patch" | cut -c34- | cut -d'?' -f1)"
        done < <(jq -r '.[] | .name as $name | .patches[] | [$name, .] | @tsv' ${manifest})

        mkdir -p "$root/angle"
        cp ${../scripts/licenses/angle/LICENSE} "$root/angle/LICENSE"
        while IFS=$'\t' read -r name src; do
          case "$name" in
            src/third_party/googletest/* | src/third_party/depot_tools | src/third_party/rust | \
            src/third_party/clang-format/* | src/third_party/six | src/third_party/jinja2 | \
            src/third_party/markupsafe) continue ;;
            src/third_party/*) ;;
            *) continue ;;
          esac
          name=''${name#src/third_party/}
          collect "$src" "$root/angle/third_party/''${name%/src}"
        done < <(jq -r 'to_entries[] | [.key, .value.path] | @tsv' ${angle.gclientDeps})
        find "$root/angle" -type d -empty -delete

        if [ -n "$missing" ]; then
          echo "no license file found for:$missing" >&2
          exit 1
        fi

        {
          cat <<'EOF'
        # Third-party components in this bundle

        Each component's license texts are in the directory of the same name next to
        this file; QEMU's are in qemu/. The patches listed here were applied to a
        component's source, so those components are modified. The patch files are in
        the component's patches/ directory, and the sources of every component are in
        third-party-sources-darwin-arm64.tar on the release page. ANGLE is built from
        the commit below and the dependencies that its DEPS file pins.

        | Component | Version | License | Source | Patches |
        |-----------|---------|---------|--------|---------|
        EOF
          {
            jq -r '.[] | "| \(.name) | \(.version) | \(.license) | \(.url) | \(
              [.patches[] | split("/")[-1][33:] | split("?")[0]] | if length > 0 then join(", ") else "none" end) |"' ${manifest}
            echo "| angle | 97d96dab705cf5b856885d42d736e2cd1881a63e | BSD-3-Clause | https://github.com/google/angle | none |"
          } | sort -f
        } > "$root/THIRD-PARTY.md"

        mkdir -p "$root/qemu/patches" qemu-source
        tar -xf ${qemu.src} -C qemu-source --strip-components=1 \
          qemu-${qemu.version}/COPYING qemu-${qemu.version}/LICENSE
        for patch in ${lib.concatStringsSep " " qemuPatches}; do
          cp "$patch" "$root/qemu/patches/$(basename "$patch" | cut -c34-)"
        done
        mkdir -p stage/share
        ln -s "$root" stage/share/licenses
        QEMU_PATCHES="$(ls "$root/qemu/patches" | paste -sd, - | sed 's/,/, /g') (in patches/ next to this file); and a cast in ui/egl-helpers.c from nix/qemu.nix, EGLNativeDisplayType to void* through uintptr_t" \
          bash ${../scripts/qemu-bundle-license.sh} stage qemu-source ${qemu.version} \
          ${lib.escapeShellArgs qemu.configureFlags}

        runHook postBuild
      '';

      installPhase = ''
        runHook preInstall
        mkdir -p "$out"
        cp -R "$root" "$out/licenses"
        jq -r '.[] | .name as $name | .outputs[] | [$name, .] | @tsv' ${manifest} > "$out/outputs.tsv"
        runHook postInstall
      '';
    }
  );

  sources = stdenvNoCC.mkDerivation (
    common
    // {
      pname = "vee-qemu-bundle-sources";

      buildPhase = ''
        runHook preBuild

        root=third-party-sources-darwin-arm64
        while IFS=$'\t' read -r name version src; do
          dir="$root/$name-$version"
          mkdir -p "$dir"
          if [ -d "$src" ]; then
            cp -R "$src" "$dir/source"
          else
            cp "$src" "$dir/$(basename "$src" | cut -c34-)"
          fi
          chmod -R u+w "$dir"
        done < <(jq -r '.[] | [.name, .version, .src] | @tsv' ${manifest})
        while IFS=$'\t' read -r name version patch; do
          mkdir -p "$root/$name-$version/patches"
          cp "$patch" "$root/$name-$version/patches/$(basename "$patch" | cut -c34- | cut -d'?' -f1)"
        done < <(jq -r '.[] | . as $c | .patches[] | [$c.name, $c.version, .] | @tsv' ${manifest})

        runHook postBuild
      '';

      installPhase = ''
        runHook preInstall
        mkdir -p "$out"
        tar --sort=name --mtime=@1 --owner=0 --group=0 --numeric-owner \
          -cf "$out/third-party-sources-darwin-arm64.tar" third-party-sources-darwin-arm64
        runHook postInstall
      '';
    }
  );
}
