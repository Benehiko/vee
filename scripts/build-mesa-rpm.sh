#!/bin/sh
#
# build-mesa-rpm.sh: rebuild Fedora 45's mesa 26.2.8 packages with vee's
# Venus patch, for a vee gaming guest. The patch removes the ring-mutex
# bottleneck that limits Direct3D 12 games on Venus. Use the packages with
# qemu-11.1.4-vee7 or later: on an older bundle, a pipeline the Mac cannot
# compile kills the game. docs/venus-macos.md explains both.
#
# It builds in a container of Fedora 45 for the given architecture and
# leaves the RPMs in ./mesa-rpms-<arch> (or the directory given second):
#
#   sh scripts/build-mesa-rpm.sh aarch64     # the guest's native driver
#   sh scripts/build-mesa-rpm.sh x86_64      # the driver inside FEX's RootFS
#
# It runs with the first of docker, nerdctl and podman that works; ENGINE=podman
# picks one. An x86_64 build on Apple Silicon runs under emulation and takes a
# long time.
#
# The spec is Fedora's, pinned to SPEC_COMMIT (the 26.2.8-1 release), plus
# the patches listed in PATCHES. The release becomes 1.vee3, so the packages
# upgrade the stock 26.2.8-1 ones and vee's 1.vee1 and 1.vee2.
set -eu

ARCH="${1:-aarch64}"
OUT="${2:-$PWD/mesa-rpms-$ARCH}"
SPEC_COMMIT=95e05bb8ea6c879b5cb8dccc3afe19c358ca018a
VEE_RELEASE=1.vee3
PATCHES="mesa-26.2.8-venus-batch-set-updates.patch"
PATCHES_URL="${PATCHES_URL:-https://raw.githubusercontent.com/Benehiko/vee/main/scripts/patches}"
# CPUS caps the container, so a build on the Mac leaves room for a running VM.
CPUS="${CPUS:-4}"

case "$ARCH" in
  aarch64) PLATFORM=linux/arm64 ;;
  x86_64) PLATFORM=linux/amd64 ;;
  *) echo "usage: $0 aarch64|x86_64 [outdir]" >&2; exit 2 ;;
esac

if [ -z "${ENGINE:-}" ]; then
  for e in docker nerdctl podman; do
    if "$e" info >/dev/null 2>&1; then ENGINE="$e"; break; fi
  done
fi
if [ -z "${ENGINE:-}" ]; then
  echo "no working container engine: install or start docker, nerdctl or podman" >&2
  exit 1
fi

Z=""
case "$("$ENGINE" --version 2>/dev/null)" in
  *podman*) Z=",Z" ;;
  Docker*) "$ENGINE" info --format '{{.SecurityOptions}}' 2>/dev/null | grep -q selinux && Z=",Z" ;;
esac

mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"

# Use the patches next to this script when they exist, else download them.
PATCH_DIR="$(cd "$(dirname "$0")" && pwd)/patches"
MOUNTS=""
for p in $PATCHES; do
  [ -f "$PATCH_DIR/$p" ] && MOUNTS="$MOUNTS -v $PATCH_DIR/$p:/patches/$p:ro$Z"
done

# shellcheck disable=SC2086,SC2016 # MOUNTS is empty or pairs of words; the script runs in the container
$ENGINE run --rm --platform "$PLATFORM" --cpus "$CPUS" -v "$OUT:/out:rw$Z" $MOUNTS \
  -e SPEC_COMMIT="$SPEC_COMMIT" -e VEE_RELEASE="$VEE_RELEASE" -e PATCHES="$PATCHES" \
  -e PATCHES_URL="$PATCHES_URL" -e CPUS="$CPUS" \
  registry.fedoraproject.org/fedora:45 sh -euc '
    dnf -y -q install git rpm-build rpmdevtools dnf-plugins-core curl bsdtar >/dev/null
    # Under the amd64 emulation of Docker Desktop on Apple Silicon, GNU tar
    # 1.35 fails to create directories in rpmbuild %prep (ENOSYS); bsdtar works.
    ln -sf bsdtar /usr/bin/tar
    git clone -q https://src.fedoraproject.org/rpms/mesa.git /src
    cd /src
    git checkout -q "$SPEC_COMMIT"
    T=/rpmbuild
    mkdir -p $T/SOURCES $T/SPECS
    cp -- * $T/SOURCES/
    n=1001
    : > /tmp/patch-lines
    for p in $PATCHES; do
      if [ -f "/patches/$p" ]; then cp "/patches/$p" "$T/SOURCES/$p"
      else curl -fsSL -o "$T/SOURCES/$p" "$PATCHES_URL/$p"; fi
      echo "Patch$n: $p" >> /tmp/patch-lines
      n=$((n + 1))
    done
    sed -i "/^Source0:/r /tmp/patch-lines" mesa.spec
    sed -i "s/^Release:.*/Release:        $VEE_RELEASE%{?dist}/" mesa.spec
    cp mesa.spec $T/SPECS/
    # Sources with a URL in the spec, then the lookaside files listed in "sources".
    spectool --define "_topdir $T" -g -C $T/SOURCES $T/SPECS/mesa.spec >/dev/null
    while read -r _ file _ hash; do
      file=${file#(}; file=${file%)}
      [ -f "$T/SOURCES/$file" ] && continue
      curl -fsSL -o "$T/SOURCES/$file" \
        "https://src.fedoraproject.org/repo/pkgs/rpms/mesa/$file/sha512/$hash/$file"
    done < sources
    dnf -y -q builddep -D "_topdir $T" $T/SPECS/mesa.spec >/dev/null
    # The spec generates more BuildRequires (Rust crates) in %generate_buildrequires.
    rpmbuild --define "_topdir $T" -br $T/SPECS/mesa.spec >/dev/null 2>&1 || true
    for f in $T/SRPMS/*.buildreqs.nosrc.rpm; do
      [ -f "$f" ] && dnf -y -q builddep "$f" >/dev/null
    done
    rpmbuild --define "_topdir $T" --define "debug_package %{nil}" \
      --define "_smp_build_ncpus $CPUS" --nocheck -bb $T/SPECS/mesa.spec \
      > /out/rpmbuild.log 2>&1 || { tail -n 40 /out/rpmbuild.log; exit 1; }
    cp $T/RPMS/*/*.rpm /out/
  '

ls "$OUT"/*.rpm
