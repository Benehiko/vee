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
# The spec is Fedora's, pinned to SPEC_COMMIT, plus two patches from the vee
# repository: scripts/patches/fedora-fex-emu-2612.patch for the spec, and
# scripts/patches/fex-2612-syscall-user-dispatch.patch, which the spec
# applies to FEX itself.
set -eu

OUT="${1:-$PWD/fex-rpms}"
SPEC_COMMIT=6a162bd1312748ad6a1fecc1cf3fd0c01de3a037
PATCHES_URL="https://raw.githubusercontent.com/Benehiko/vee/main/scripts/patches"
PATCH_URL="${PATCH_URL:-$PATCHES_URL/fedora-fex-emu-2612.patch}"
FEX_PATCH_URL="${FEX_PATCH_URL:-$PATCHES_URL/fex-2612-syscall-user-dispatch.patch}"
RELEASE="$(rpm -E %fedora)"

command -v podman >/dev/null || { echo "install podman first: sudo dnf install -y podman" >&2; exit 1; }
mkdir -p "$OUT"

# PATCH_FILE and FEX_PATCH_FILE use local copies of the patches instead of
# downloading them.
MOUNTS=""
[ -n "${PATCH_FILE:-}" ] && MOUNTS="-v $(realpath "$PATCH_FILE"):/patch:ro,Z"
[ -n "${FEX_PATCH_FILE:-}" ] && MOUNTS="$MOUNTS -v $(realpath "$FEX_PATCH_FILE"):/fex-patch:ro,Z"

# shellcheck disable=SC2086 # MOUNTS is empty or pairs of words
podman run --rm -v "$OUT:/out:Z" $MOUNTS -e SPEC_COMMIT="$SPEC_COMMIT" -e PATCH_URL="$PATCH_URL" \
  -e FEX_PATCH_URL="$FEX_PATCH_URL" "registry.fedoraproject.org/fedora:$RELEASE" sh -euc '
    dnf -y -q install git rpm-build rpmdevtools dnf-plugins-core patch curl python3-packaging >/dev/null
    git clone -q https://src.fedoraproject.org/rpms/fex-emu.git /src
    cd /src
    git checkout -q "$SPEC_COMMIT"
    if [ -f /patch ]; then patch -p1 < /patch; else curl -fsSL "$PATCH_URL" | patch -p1; fi
    if [ -f /fex-patch ]; then cp /fex-patch fex-2612-syscall-user-dispatch.patch
    else curl -fsSL -o fex-2612-syscall-user-dispatch.patch "$FEX_PATCH_URL"; fi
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
