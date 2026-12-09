#!/bin/sh
#
# build-fex-rpm.sh: build Fedora's fex-emu packages at FEX-2612 for a vee
# gaming guest. Fedora packages FEX 2604 at most; 2612 carries the fixes the
# DirectX 12 guide relies on. Run it in the Fedora guest. It builds in a
# podman container of the guest's own Fedora release and leaves the RPMs in
# ./fex-rpms (or the directory given as the first argument):
#
#   sh build-fex-rpm.sh
#   sudo dnf install ./fex-rpms/*.rpm
#
# The spec is Fedora's, pinned to SPEC_COMMIT, plus
# scripts/patches/fedora-fex-emu-2612.patch from the vee repository.
set -eu

OUT="${1:-$PWD/fex-rpms}"
SPEC_COMMIT=6a162bd1312748ad6a1fecc1cf3fd0c01de3a037
PATCH_URL="${PATCH_URL:-https://raw.githubusercontent.com/Benehiko/vee/main/scripts/patches/fedora-fex-emu-2612.patch}"
RELEASE="$(rpm -E %fedora)"

command -v podman >/dev/null || { echo "install podman first: sudo dnf install -y podman" >&2; exit 1; }
mkdir -p "$OUT"

# PATCH_FILE uses a local copy of the patch instead of downloading it.
PATCH_MOUNT=""
[ -n "${PATCH_FILE:-}" ] && PATCH_MOUNT="-v $(realpath "$PATCH_FILE"):/patch:ro,Z"

# shellcheck disable=SC2086 # PATCH_MOUNT is empty or two words
podman run --rm -v "$OUT:/out:Z" $PATCH_MOUNT -e SPEC_COMMIT="$SPEC_COMMIT" -e PATCH_URL="$PATCH_URL" \
  "registry.fedoraproject.org/fedora:$RELEASE" sh -euc '
    dnf -y -q install git rpm-build rpmdevtools dnf-plugins-core patch curl python3-packaging >/dev/null
    git clone -q https://src.fedoraproject.org/rpms/fex-emu.git /src
    cd /src
    git checkout -q "$SPEC_COMMIT"
    if [ -f /patch ]; then patch -p1 < /patch; else curl -fsSL "$PATCH_URL" | patch -p1; fi
    T=/rpmbuild
    mkdir -p $T/SOURCES $T/SPECS
    cp -- * $T/SOURCES/
    cp fex-emu.spec $T/SPECS/
    # Sources with a URL in the spec, then the lookaside files listed in "sources".
    spectool --define "_topdir $T" -g -C $T/SOURCES $T/SPECS/fex-emu.spec >/dev/null
    while read -r _ file _ hash; do
      file=${file#(}; file=${file%)}
      [ -f "$T/SOURCES/$file" ] && continue
      curl -fsSL -o "$T/SOURCES/$file" \
        "https://src.fedoraproject.org/repo/pkgs/rpms/fex-emu/$file/sha512/$hash/$file"
    done < sources
    dnf -y -q builddep -D "_topdir $T" $T/SPECS/fex-emu.spec >/dev/null
    rpmbuild --define "_topdir $T" -bb $T/SPECS/fex-emu.spec > /out/rpmbuild.log 2>&1 ||
      { tail -n 40 /out/rpmbuild.log; exit 1; }
    cp $T/RPMS/*/*.rpm /out/
  '

ls "$OUT"/*.rpm
