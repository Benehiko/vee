#!/usr/bin/env bash
#
# bundle-licenses-macos.sh: ship the license texts of every third-party
# library in a macOS vee-qemu bundle, and list where their sources come from.
#
# QEMU's own GPLv2 files come from qemu-bundle-license.sh. This script covers
# the rest of lib/: the Homebrew libraries dylibbundler copied in, ANGLE, and
# the components built from source (virglrenderer, MoltenVK and the libraries
# MoltenVK compiles in). Each component gets share/licenses/<name>/ with its
# license files, and share/licenses/THIRD-PARTY.md lists every component with
# its version, license, source and any vee patches (Apache-2.0 section 4(b)
# asks modified files to say they were changed).
#
# Usage: bundle-licenses-macos.sh <bundle-dir> [<sources-list>]
#
# <sources-list>  optional file to write one "<name> <url>" line per Homebrew
#                 component; the release workflow downloads these so the
#                 sources of the (L)GPL libraries sit next to the bundle.
#
# Env (all optional; a component built from source is listed only when set):
#   VIRGL_SRC, VIRGL_REF   utmapp/virglrenderer checkout and commit
#   VIRGL_PATCH            patch files applied to virglrenderer
#   MVK_SRC, MVK_REF       utmapp/MoltenVK checkout (after fetchDependencies)
#   SPVC_SRC, SPVC_REV     patched SPIRV-Cross checkout MoltenVK was built with
#   MVK_PATCH, SPVC_PATCH  patch files applied to MoltenVK and SPIRV-Cross
#                          (space-separated when there is more than one)
set -euo pipefail

BUNDLE="${1:?bundle dir}"
SOURCES_LIST="${2:-}"
LIC_ROOT="$BUNDLE/share/licenses"
VENDORED="$(cd "$(dirname "$0")" && pwd)/licenses"
INDEX="$LIC_ROOT/THIRD-PARTY.md"
CELLAR="$(brew --cellar)"
mkdir -p "$LIC_ROOT"
[[ -n "$SOURCES_LIST" ]] && : > "$SOURCES_LIST"

MISSING=()
ROWS=()

# License-looking files at the top of a source tree or keg.
license_files() {
  find "$1" -maxdepth 1 -type f | while read -r f; do
    b="$(basename "$f")"
    if echo "$b" | grep -qiE '^(licen[cs]e|copying|copyright|notice|patents|unlicense)|^(a?gpl|lgpl|mit|bsd|apache|mpl|isc|zlib)[-._0-9]'; then
      echo "$f"
    fi
  done
}

# copy_licenses <component> <dir>...: copy each dir's license files into
# share/licenses/<component>/; the first dir's files land at the top level and
# later dirs (bundled dependencies) under a subdirectory of their own name.
copy_licenses() {
  local name="$1"; shift
  local dest="$LIC_ROOT/$name" first=1 found=0
  mkdir -p "$dest"
  for dir in "$@"; do
    local sub="$dest"
    [[ $first -eq 1 ]] || sub="$dest/$(basename "$dir")"
    first=0
    while read -r f; do
      [[ -n "$f" ]] || continue
      mkdir -p "$sub"
      cp "$f" "$sub/"
      found=1
    done < <(license_files "$dir")
    # LICENSES/ holds REUSE-style per-license texts (SPIRV-Cross, Vulkan-Headers).
    if [[ -d "$dir/LICENSES" ]]; then
      mkdir -p "$sub/LICENSES"
      cp "$dir"/LICENSES/* "$sub/LICENSES/"
      found=1
    fi
  done
  # A keg without license files (the ANGLE tap's) falls back to the copy
  # vendored under scripts/licenses/<component>/.
  if [[ $found -eq 0 && -d "$VENDORED/$name" ]]; then
    cp -R "$VENDORED/$name"/. "$dest/"
    found=1
  fi
  [[ $found -eq 1 ]] || MISSING+=("$name")
}

# The keg a bundled dylib came from: <cellar>/<formula>/<version>.
keg_of() {
  local hit
  hit="$(find "$CELLAR" -mindepth 4 -maxdepth 4 -path "*/lib/$1" -print -quit 2>/dev/null)"
  [[ -n "$hit" ]] && dirname "$(dirname "$hit")"
}

# Homebrew metadata for a keg: "<license>\t<homepage>\t<source url>". The
# source URL comes from the keg's SBOM, which records the tarball this keg was
# built from; the formula's current URL can name a newer release.
brew_meta() {
  local keg="$1" formula tap
  formula="$(basename "$(dirname "$keg")")"
  tap="$(python3 -c 'import json,sys; print((json.load(open(sys.argv[1])).get("source") or {}).get("tap") or "")' "$keg/INSTALL_RECEIPT.json" 2>/dev/null || true)"
  [[ -n "$tap" && "$tap" != "homebrew/core" ]] && formula="$tap/$formula"
  brew info --json=v2 "$formula" 2>/dev/null | python3 -c '
import json, sys
name, sbom = sys.argv[1], sys.argv[2]
f = (json.load(sys.stdin).get("formulae") or [{}])[0]
lic = f.get("license")
if isinstance(lic, dict):
    lic = json.dumps(lic)
url = ""
try:
    for p in json.load(open(sbom)).get("packages", []):
        loc = p.get("downloadLocation") or ""
        if p.get("name") == name and loc.startswith("http") and "ghcr.io/" not in loc:
            url = loc
            break
except OSError:
    pass
url = url or ((f.get("urls") or {}).get("stable") or {}).get("url") or ""
print("\t".join([str(lic or "unknown"), f.get("homepage") or "", url]))
' "$(basename "$(dirname "$keg")")" "$keg/sbom.spdx.json" 2>/dev/null || printf 'unknown\t\t\n'
}

# Homebrew libraries, one component per keg.
SEEN=" "
for lib in "$BUNDLE"/lib/*.dylib; do
  [[ -L "$lib" ]] && continue
  name="$(basename "$lib")"
  case "$name" in
    libMoltenVK.dylib) [[ -n "${MVK_SRC:-}" ]] && continue ;;
    libvirglrenderer*) [[ -n "${VIRGL_SRC:-}" ]] && continue ;;
  esac
  keg="$(keg_of "$name" || true)"
  if [[ -z "$keg" ]]; then
    MISSING+=("$name (no Homebrew keg)")
    continue
  fi
  formula="$(basename "$(dirname "$keg")")"
  case "$SEEN" in *" $formula "*) continue ;; esac
  SEEN="$SEEN$formula "
  version="$(basename "$keg")"
  copy_licenses "$formula" "$keg"
  IFS=$'\t' read -r license homepage url < <(brew_meta "$keg")
  ROWS+=("| $formula | $version | $license | ${url:-$homepage} | none |")
  [[ -n "$SOURCES_LIST" && -n "$url" ]] && echo "$formula $url" >> "$SOURCES_LIST"
done

if [[ -n "${VIRGL_SRC:-}" ]]; then
  copy_licenses virglrenderer "$VIRGL_SRC"
  virgl_mod="none"
  if [[ -n "${VIRGL_PATCH:-}" ]]; then
    virgl_mod="$(for p in $VIRGL_PATCH; do basename "$p"; done | paste -sd, - | sed 's/,/, /g')"
    mkdir -p "$LIC_ROOT/virglrenderer/patches"
    # shellcheck disable=SC2086 # space-separated list of patch files
    cp $VIRGL_PATCH "$LIC_ROOT/virglrenderer/patches/"
  fi
  ROWS+=("| virglrenderer | utmapp/virglrenderer@${VIRGL_REF:-unknown} | MIT | https://github.com/utmapp/virglrenderer | $virgl_mod |")
fi

if [[ -n "${MVK_SRC:-}" ]]; then
  # MoltenVK compiles these into libMoltenVK.dylib; SPIRV-Cross comes from the
  # patched checkout when there is one.
  deps=()
  for d in "${SPVC_SRC:-$MVK_SRC/External/SPIRV-Cross}" "$MVK_SRC/External/SPIRV-Tools" \
           "$MVK_SRC/External/cereal" "$MVK_SRC/External/Vulkan-Headers"; do
    [[ -d "$d" ]] && deps+=("$d")
  done
  copy_licenses MoltenVK "$MVK_SRC" ${deps[@]+"${deps[@]}"}
  mvk_mod="none"
  [[ -n "${MVK_PATCH:-}" ]] && mvk_mod="$(for p in $MVK_PATCH; do basename "$p"; done | paste -sd, - | sed 's/,/, /g')"
  spvc_mod="none"
  [[ -n "${SPVC_PATCH:-}" ]] && spvc_mod="$(for p in $SPVC_PATCH; do basename "$p"; done | paste -sd, - | sed 's/,/, /g')"
  ROWS+=("| MoltenVK | utmapp/MoltenVK@${MVK_REF:-unknown} | Apache-2.0 | https://github.com/utmapp/MoltenVK | $mvk_mod |")
  ROWS+=("| SPIRV-Cross (in MoltenVK) | utmapp/SPIRV-Cross@${SPVC_REV:-unknown} | Apache-2.0 | https://github.com/utmapp/SPIRV-Cross | $spvc_mod |")
  ROWS+=("| SPIRV-Tools (in MoltenVK) | MoltenVK pin | Apache-2.0 | https://github.com/KhronosGroup/SPIRV-Tools | none |")
  ROWS+=("| cereal (in MoltenVK) | MoltenVK pin | BSD-3-Clause | https://github.com/USCiLab/cereal | none |")
  ROWS+=("| Vulkan-Headers (in MoltenVK) | MoltenVK pin | Apache-2.0 OR MIT | https://github.com/KhronosGroup/Vulkan-Headers | none |")
  mkdir -p "$LIC_ROOT/MoltenVK/patches"
  for p in ${MVK_PATCH:-} ${SPVC_PATCH:-}; do
    [[ -n "$p" && -f "$p" ]] && cp "$p" "$LIC_ROOT/MoltenVK/patches/"
  done
fi

if [[ ${#MISSING[@]} -gt 0 ]]; then
  printf 'error: no license file found for: %s\n' "${MISSING[@]}" >&2
  exit 1
fi

{
  cat <<'EOF'
# Third-party components in this bundle

Each component's license texts are in the directory of the same name next to
this file; QEMU's are in qemu/. "vee patch" names the patch vee applied to a
component's source. Those components are modified: the patch files are in
MoltenVK/patches/ and on the release page, which also carries the source
tarball of every Homebrew component (third-party-sources-darwin-arm64.tar).

| Component | Version | License | Source | vee patch |
|-----------|---------|---------|--------|-----------|
EOF
  printf '%s\n' "${ROWS[@]}" | sort -f
} > "$INDEX"

echo "==> Wrote third-party licenses for ${#ROWS[@]} components to $LIC_ROOT"
