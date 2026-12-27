#!/usr/bin/env bash
#
# build-qemu-macos.sh — build a self-contained, virgl-capable qemu-system-aarch64
# bundle for vee on Apple Silicon macOS, and package it as the
# qemu-system-aarch64-darwin-arm64.tar.gz release asset.
#
# The produced bundle has the layout vee's qemubin package extracts into ~/.vee:
#
#   bin/qemu-system-aarch64        (rpath -> @loader_path/../lib)
#   lib/*.dylib                    (ANGLE, virglrenderer, epoxy, MoltenVK, deps)
#   share/qemu/...                 (datadir incl. edk2-aarch64-code.fd, vars)
#
# Why a bundle: stock/Homebrew QEMU on macOS has no virglrenderer, so guest 3D is
# software-only. Accelerated virtio-gpu needs QEMU built --enable-virglrenderer
# against a macOS-patched virglrenderer + ANGLE (GLES->Metal), plus MoltenVK for
# Venus/Vulkan. None of that is on a stock macOS system, so we vendor it.
#
# This mirrors the established UTM / knazarov(qemu-virgl) / startergo recipe. It
# must run on an Apple Silicon macOS runner (e.g. GitHub's macos-15). It is the
# load-bearing, hard-to-test step — expect to iterate the ANGLE/virgl pinning.
#
# Usage: QEMU_VERSION=10.0.2 VEE_SUFFIX=vee1 ./scripts/build-qemu-macos.sh
set -euo pipefail

QEMU_VERSION="${QEMU_VERSION:?set QEMU_VERSION, e.g. 10.0.2}"
VEE_SUFFIX="${VEE_SUFFIX:-vee1}"
WORK="${WORK:-$(pwd)/qemu-build}"
OUT="${OUT:-$(pwd)/dist}"
ASSET="qemu-system-aarch64-darwin-arm64"
JOBS="$(sysctl -n hw.ncpu)"
# Resolve script/repo paths up front, before any cd, so the entitlements plist
# and the license helper are found regardless of the working directory later.
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

if [[ "$(uname -s)" != "Darwin" || "$(uname -m)" != "arm64" ]]; then
  echo "error: this script must run on an Apple Silicon (arm64) macOS host" >&2
  exit 1
fi

echo "==> Installing build dependencies via Homebrew"
# Best-effort: a failure fetching one unrelated tap must not abort the build;
# the installs below fail on their own if the formulae are truly unavailable.
brew update || echo "warning: brew update failed; continuing with existing formulae" >&2
# Base QEMU build deps. spice-protocol is headers only: QEMU needs them for the
# qemu-vdagent chardev behind vee's shared clipboard (--enable-spice-protocol
# fails the build when they are missing).
brew install meson ninja pkg-config glib pixman dtc capstone libslirp \
  jpeg-turbo libpng curl ncurses dylibbundler bzip2 spice-protocol

# virglrenderer >= 1.0 + ANGLE (GLES->Metal) + patched libepoxy for accelerated
# virtio-gpu. QEMU 10.x's virtio-gpu-virgl.c requires VIRGL_VERSION_MAJOR >= 1
# (virglrenderer 1.0.0, Oct 2023); the old knazarov/qemu-virgl tap is abandoned
# (last commit 2021) and pins a pre-1.0 virglrenderer, so QEMU 10.x fails to
# compile against it. The maintained successor is the startergo tap family,
# which carries Akihiko Odaki's macOS ANGLE/Metal patches on top of
# virglrenderer 1.x. MoltenVK provides host Vulkan for the Venus path.
#
# If the tap is unavailable we fall back to Homebrew core's virglrenderer, which
# is now >= 1.0 and therefore still COMPILES with QEMU 10.x — but without ANGLE
# it renders in software (no Metal acceleration). We warn in that case.
GL_ACCEL=1
# startergo/virglrenderer/virglrenderer transitively depends (per its formula)
# on startergo/angle/angle, startergo/libepoxy/libepoxy and molten-vk; angle in
# turn build-depends on startergo/gn/gn. So we only need to install the
# virglrenderer formula and Homebrew pulls the rest — but all four taps must be
# tapped and trusted first. Homebrew >= 6 requires explicit per-tap trust before
# it will load third-party formulae, and while an untrusted tap is merely
# *present* it refuses to resolve even core formulae. Trust these four specific
# taps (scoped, not a global trust bypass); a no-op on older Homebrew.
GL_TAPS=(startergo/virglrenderer startergo/angle startergo/gn startergo/libepoxy)
# Taps clone anonymously over https. A user gitconfig that rewrites
# https://github.com/ to ssh would route brew's clone through ssh auth instead
# (and fail wherever the ssh agent is gated) — and brew scrubs the env, so no
# per-process git config can reach its clone. Pre-clone each tap ourselves
# with a longest-match identity rule that beats any such rewrite; brew then
# adopts the existing directory.
export GIT_CONFIG_COUNT=1 \
  GIT_CONFIG_KEY_0="url.https://github.com/startergo/.insteadOf" \
  GIT_CONFIG_VALUE_0="https://github.com/startergo/"
for t in "${GL_TAPS[@]}"; do
  tap_dir="$(brew --repository)/Library/Taps/${t%%/*}/homebrew-${t##*/}"
  if [[ ! -d "$tap_dir" ]]; then
    git clone --depth 1 "https://github.com/${t%%/*}/homebrew-${t##*/}" "$tap_dir" || true
  fi
  brew tap "$t" 2>/dev/null || true
  brew trust "$t" 2>/dev/null || true
done
# Install the GL deps one by one, tolerating per-formula link failures (the
# ANGLE tap bundles vulkan headers that collide with the vulkan-headers
# formula's symlinks): a failed link still leaves a usable keg, but inside a
# single dependent install it aborts the whole chain.
for f in startergo/gn/gn startergo/libepoxy/libepoxy startergo/angle/angle; do
  brew install "$f" 2>/dev/null || true
done
if ! brew install startergo/virglrenderer/virglrenderer; then
  # A failed `brew link` (the ANGLE tap bundles vulkan headers that collide
  # with the vulkan-headers formula) still leaves usable kegs behind, and the
  # include/lib paths below come from `brew --prefix`, which resolves unlinked
  # kegs — only a missing keg means the stack is really unavailable.
  if brew list startergo/virglrenderer/virglrenderer >/dev/null 2>&1; then
    echo "note: virglrenderer keg installed but not linked (header conflicts) — continuing with keg paths" >&2
  else
    # No macOS Homebrew-core virglrenderer exists to fall back to, so build a
    # plain HVF QEMU without accelerated virtio-gpu (2D still works; guests
    # run fast under HVF). Untap the third-party taps so they don't poison
    # core resolution.
    echo "warning: startergo virglrenderer tap unavailable; building WITHOUT accelerated virtio-gpu (HVF + 2D only)" >&2
    brew untap "${GL_TAPS[@]}" 2>/dev/null || true
    brew install libepoxy || true
    GL_ACCEL=0
  fi
fi
brew install molten-vk vulkan-headers || true

BREW_PREFIX="$(brew --prefix)"
# Collect pkg-config paths for the (possibly cellar-pinned) GL deps. Probe both
# the ANGLE-tap formula names and the core fallbacks; missing ones are skipped.
PKGS="$BREW_PREFIX/lib/pkgconfig:$BREW_PREFIX/share/pkgconfig"
for f in angle libangle libepoxy-angle libepoxy virglrenderer; do
  p="$(brew --prefix "$f" 2>/dev/null || true)"
  [[ -n "$p" ]] && PKGS="$p/lib/pkgconfig:$PKGS"
done
export PKG_CONFIG_PATH="$PKGS"

# Venus on macOS needs a virglrenderer that runs its render server there.
# Upstream (and the startergo tap) fail on macOS: the render-server socketpair
# asks for SOCK_SEQPACKET, which macOS lacks, the worker jail requires an
# O_NONBLOCK kqueue, which macOS rejects, and the swapchain path assumes the
# host can export dma-bufs, which MoltenVK cannot. UTM's macos-next branch
# fixes all three (stream sockets with framing, a blocking kqueue, emulated
# dma-buf export over Metal heaps) and is what UTM itself ships, at the
# commit below (UTM's patches/sources). Build it with UTM's options against
# the bottled ANGLE and libepoxy, and link QEMU against it.
#
# Each Venus context runs in its own worker process. On macOS, macos-next
# posix_spawns the worker (fork and exec), so it can reach XPC services such
# as MTLCompilerService; a child forked without exec cannot. Thread workers
# share one process, one context list keyed by context ID and one global
# renderer lock across every context, and break under the context churn Wine
# and Steam cause: a context ID reused before the old context is gone routes
# commands into the dead context, and one blocking submit stalls all others.
# VEE_VIRGL_UTM=0 keeps the startergo bottle (virgl GL only, no Venus).
VIRGL_PREFIX=""
if [[ "$GL_ACCEL" == "1" && "${VEE_VIRGL_UTM:-1}" == "1" ]]; then
  VIRGL_REF="${VEE_VIRGL_REF:-dd0652b13e589c4c124ea79123a3adcd85173f4f}"
  echo "==> Building virglrenderer (utmapp/virglrenderer @ ${VIRGL_REF:0:12})"
  brew install meson ninja || true
  # virglrenderer's gallium build generates code with PyYAML.
  if ! python3 -c 'import yaml' >/dev/null 2>&1; then
    PIP_REQUIRE_VIRTUALENV=false python3 -m pip install --user pyyaml >/dev/null 2>&1 ||
      PIP_REQUIRE_VIRTUALENV=false python3 -m pip install --break-system-packages pyyaml >/dev/null 2>&1 ||
      PIP_REQUIRE_VIRTUALENV=false python3 -m pip install --user --break-system-packages pyyaml >/dev/null 2>&1 ||
      true
  fi
  python3 -c 'import yaml' || { echo "error: PyYAML unavailable for $(command -v python3); virglrenderer cannot configure" >&2; exit 1; }
  VIRGL_SRC="$WORK/virglrenderer-src"
  VIRGL_PREFIX="$WORK/virglrenderer-prefix"
  rm -rf "$VIRGL_SRC" "$VIRGL_PREFIX"
  git clone --filter=blob:none https://github.com/utmapp/virglrenderer.git "$VIRGL_SRC"
  git -C "$VIRGL_SRC" checkout --quiet "$VIRGL_REF"
  # Ring threads look up reply and command-stream resources while the worker's
  # main thread adds and removes the resource behind each guest thread's ring
  # (Mesa's multi-ring Venus). An insert that rehashes frees the entry array,
  # so vkr_context_get_resource must read the entry before it drops the lock;
  # the patch does, and fixes contexts dying with "invalid res_id" or "failed
  # to look up object". Upstream has the same code.
  #
  # Mesa creates most pipelines without waiting for the reply, so it never
  # learns when MoltenVK rejects one, and the guest's next bind of it used to
  # kill the context. virglrenderer-keep-failed-pipelines.patch keeps an empty
  # object for each failed pipeline and drops the binds and draws that use it,
  # so the game loses those draws instead of its device.
  #
  # Under thermal pressure macOS moves the render server's work to the
  # efficiency cores. virglrenderer-qos-boost.patch spawns the server and its
  # context workers as a UI application, as taskpolicy -a does, with every
  # thread at user-interactive QoS; VEE_QOS_BOOST=0 in QEMU's environment
  # turns it off.
  VIRGL_PATCH_APPLIED=""
  for VIRGL_PATCH in "$SCRIPT_DIR/patches/virglrenderer-utm-resource-lookup-race.patch" \
                     "$SCRIPT_DIR/patches/virglrenderer-keep-failed-pipelines.patch" \
                     "$SCRIPT_DIR/patches/virglrenderer-qos-boost.patch" \
                     "$SCRIPT_DIR/patches/virglrenderer-pipeline-threads.patch" \
                     "$SCRIPT_DIR/patches/virglrenderer-ring-idle-recheck.patch"; do
    [[ -f "$VIRGL_PATCH" ]] || continue
    echo "==> Applying $(basename "$VIRGL_PATCH") to virglrenderer"
    patch -d "$VIRGL_SRC" -p1 --no-backup-if-mismatch < "$VIRGL_PATCH"
    VIRGL_PATCH_APPLIED="${VIRGL_PATCH_APPLIED:+$VIRGL_PATCH_APPLIED }$VIRGL_PATCH"
    mkdir -p "$OUT"
    cp "$VIRGL_PATCH" "$OUT/"
  done
  ANGLE_P="$(brew --prefix startergo/angle/angle)"
  EPOXY_P="$(brew --prefix startergo/libepoxy/libepoxy)"
  ( cd "$VIRGL_SRC" &&
    meson setup build --prefix="$VIRGL_PREFIX" --libdir=lib --buildtype=release \
      "-Dc_args=-I$ANGLE_P/include" "-Dcpp_args=-I$ANGLE_P/include" "-Dobjc_args=-I$ANGLE_P/include" \
      "--pkg-config-path=$ANGLE_P/lib/pkgconfig:$EPOXY_P/lib/pkgconfig" \
      "-Ddrm-renderers=[]" -Dvenus=true -Dcheck-gl-errors=false \
      -Drender-server-mode=process -Drender-server-worker=process \
      -Dtests=false -Dvideo=false -Dtracing=none &&
    meson compile -C build &&
    meson install -C build )
  export PKG_CONFIG_PATH="$VIRGL_PREFIX/lib/pkgconfig:$PKG_CONFIG_PATH"
fi

# QEMU's configure creates a Python venv (mkvenv) that needs "distlib" (and
# importable meson/pycotap, else it tries a pip install that a restrictive
# user pip.conf can veto) to build console-script wrappers. Newer runner
# Pythons (3.12+, incl. Homebrew's 3.14) are PEP 668 "externally managed", so
# a bare `pip install --user` fails (and previously did so silently), leaving
# configure to abort with "found no usable distlib". Install into the exact
# python3 configure will pick, tolerating the externally-managed marker and
# overriding pip.conf's require-virtualenv/require-hashes for just this
# install. Try the ordinary path first, then fall back.
PYBIN="$(command -v python3)"
PYPKGS=(distlib meson pycotap)
# Exported for the whole build: configure's mkvenv runs pip itself (qemu.qmp
# et al) and inherits any restrictive user pip.conf otherwise.
export PIP_REQUIRE_VIRTUALENV=false PIP_REQUIRE_HASHES=0
echo "==> Ensuring ${PYPKGS[*]} for $PYBIN ($("$PYBIN" --version 2>&1))"
if ! "$PYBIN" -c 'import distlib, mesonbuild, pycotap' >/dev/null 2>&1; then
  "$PYBIN" -m pip install --user "${PYPKGS[@]}" >/dev/null 2>&1 ||
    "$PYBIN" -m pip install --break-system-packages "${PYPKGS[@]}" >/dev/null 2>&1 ||
    "$PYBIN" -m pip install --user --break-system-packages "${PYPKGS[@]}" >/dev/null 2>&1 ||
    true
fi
"$PYBIN" -c 'import distlib; print("distlib", distlib.__version__)' ||
  echo "warning: distlib still unavailable for $PYBIN; QEMU mkvenv may fail" >&2

echo "==> Fetching QEMU $QEMU_VERSION"
mkdir -p "$WORK" && cd "$WORK"
curl -fsSL "https://download.qemu.org/qemu-${QEMU_VERSION}.tar.xz" -o qemu.tar.xz
rm -rf "qemu-${QEMU_VERSION}"
tar xf qemu.tar.xz
cd "qemu-${QEMU_VERSION}"

# Cocoa OpenGL support: upstream ui/cocoa is 2D-only (no dpy_gl ops), so
# "-display cocoa,gl=es" refuses on every unpatched build. This is Akihiko
# Odaki's cocoa-GL work, via startergo's qemu-v07 rebase, ported to this QEMU
# version. Shipped as a patch-file release asset next to the tarball, like the
# egl-helpers cast below (GPLv2 §3).
COCOA_GL_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-cocoa-gl.patch"
if [[ -f "$COCOA_GL_PATCH" ]]; then
  echo "==> Applying $(basename "$COCOA_GL_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$COCOA_GL_PATCH"
  mkdir -p "$OUT"
  cp "$COCOA_GL_PATCH" "$OUT/"
else
  echo "warning: no cocoa-GL patch for QEMU ${QEMU_VERSION}; the cocoa display will be 2D-only" >&2
fi

# Venus maps host-visible blobs into the guest. 4K-page guests place them at
# 4K offsets, which macOS refuses for MAP_FIXED mmaps (16K pages) and which
# HVF cannot map at its default 16K granule. This patch (Lucas Amaral's
# qemu-devel series, rebased) falls back to a subregion for unaligned blobs,
# adds -accel hvf,ipa-granule=4k for macOS 26+, and advertises
# VIRTIO_GPU_F_BLOB_ALIGNMENT to guests that support it (Linux 7.2+).
VENUS_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-venus-blob-alignment.patch"
if [[ -f "$VENUS_PATCH" ]]; then
  echo "==> Applying $(basename "$VENUS_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$VENUS_PATCH"
  mkdir -p "$OUT"
  cp "$VENUS_PATCH" "$OUT/"
  VENUS_PATCHED=1
fi

# Display pacing: on macOS, vrend reports GL fences only through QEMU's fence
# poll, whose 10 ms period caps the guest desktop near 25 fps, and the cocoa
# window redraws every 30 ms. This patch polls every 1 ms while work is in
# flight and redraws at the screen's refresh rate.
PACING_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-display-pacing.patch"
if [[ -f "$PACING_PATCH" ]]; then
  echo "==> Applying $(basename "$PACING_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$PACING_PATCH"
  mkdir -p "$OUT"
  cp "$PACING_PATCH" "$OUT/"
  PACING_PATCHED=1
fi

# App Nap coalesces the timers of a background app, so once the QEMU window
# is hidden the guest's timer interrupts arrive tens to hundreds of
# milliseconds late. This patch opts the process out for its lifetime.
NOAPPNAP_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-cocoa-no-app-nap.patch"
if [[ -f "$NOAPPNAP_PATCH" ]]; then
  echo "==> Applying $(basename "$NOAPPNAP_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$NOAPPNAP_PATCH"
  mkdir -p "$OUT"
  cp "$NOAPPNAP_PATCH" "$OUT/"
  NOAPPNAP_PATCHED=1
fi

# Under HVF a blob mapped with MAP_FIXED over the hostmem window stays
# invisible to the guest: Hypervisor.framework keeps mapping the window's
# original pages. Any Venus blob that landed 16K-aligned read back as zeros.
# This patch maps every blob as a subregion when HVF is the accelerator.
SUBREGION_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-hvf-blob-subregion.patch"
if [[ -f "$SUBREGION_PATCH" ]]; then
  echo "==> Applying $(basename "$SUBREGION_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$SUBREGION_PATCH"
  mkdir -p "$OUT"
  cp "$SUBREGION_PATCH" "$OUT/"
  SUBREGION_PATCHED=1
fi

# Under thermal pressure macOS moves low-QoS threads to the efficiency cores
# and games drop to about 10 fps. Every QEMU thread, vCPUs and main loop
# included, runs at user-interactive QoS; VEE_QOS_BOOST=0 turns it off.
QOS_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-qos-boost.patch"
if [[ -f "$QOS_PATCH" ]]; then
  echo "==> Applying $(basename "$QOS_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$QOS_PATCH"
  mkdir -p "$OUT"
  cp "$QOS_PATCH" "$OUT/"
  QOS_PATCHED=1
fi

# QEMU refuses a resource whose guest memory comes in more than 16384 pieces.
# With fragmented guest memory a large texture upload exceeds that, and the
# program that sent it loses its GL context. This patch raises the limit.
ENTRIES_PATCH="$SCRIPT_DIR/patches/qemu-${QEMU_VERSION}-virtio-gpu-backing-entries.patch"
if [[ -f "$ENTRIES_PATCH" ]]; then
  echo "==> Applying $(basename "$ENTRIES_PATCH")"
  patch -p1 --no-backup-if-mismatch < "$ENTRIES_PATCH"
  mkdir -p "$OUT"
  cp "$ENTRIES_PATCH" "$OUT/"
  ENTRIES_PATCHED=1
fi

# ui/egl-helpers.c passes an EGLNativeDisplayType straight to
# eglGetPlatformDisplayEXT, whose prototype takes void*. Mesa's eglplatform.h
# defines the native type as a pointer, so upstream never notices; ANGLE's
# defines it as int on macOS, which Xcode 15+ clang rejects outright
# (-Wint-conversion is an error). Cast through uintptr_t — valid for both
# header families, a no-op wherever upstream compiles today.
#
# Keep a pristine copy: the exact change is published as a patch-file release
# asset next to the upstream tarball, so the two together are the complete
# corresponding source for this bundle (GPLv2 §3).
cp ui/egl-helpers.c ui/egl-helpers.c.orig
perl -pi -e \
  's/eglGetPlatformDisplayEXT\(platform, native, NULL\)/eglGetPlatformDisplayEXT(platform, (void *)(uintptr_t)native, NULL)/' \
  ui/egl-helpers.c
if ! grep -q '(void \*)(uintptr_t)native' ui/egl-helpers.c; then
  echo "error: egl-helpers.c ANGLE cast patch did not apply — upstream changed the call site; update the perl expression" >&2
  exit 1
fi
mkdir -p "$OUT"
PATCH_FILE="$OUT/qemu-${QEMU_VERSION}-macos-egl-helpers.patch"
diff -u -L a/ui/egl-helpers.c -L b/ui/egl-helpers.c \
  ui/egl-helpers.c.orig ui/egl-helpers.c > "$PATCH_FILE" && rc=0 || rc=$?
# diff exits 1 when the files differ — anything else means no diff (0) or
# trouble (2), both of which would publish a wrong/empty patch asset.
[[ $rc -eq 1 ]] || { echo "error: egl-helpers.c patch diff failed (diff rc=$rc)" >&2; exit 1; }
rm ui/egl-helpers.c.orig

echo "==> Configuring QEMU (cocoa + opengl + virglrenderer + hvf, aarch64-softmmu)"
# ANGLE ships no pkg-config file, and the patched libepoxy's headers #include
# <EGL/...> from ANGLE, so PKG_CONFIG_PATH alone leaves QEMU unable to find
# EGL/eglplatform.h. QEMU 10.x also does not thread configure's --extra-cflags
# through to its ui/egl-*.c objects, so pass the ANGLE/epoxy/virgl include and
# lib dirs through CPATH/LIBRARY_PATH (which clang always honors) — plus the
# matching --extra-* flags. Probe both tap and core formula names.
GLFLAGS=""
for f in angle libangle libepoxy-angle libepoxy virglrenderer; do
  p="$(brew --prefix "$f" 2>/dev/null || true)"
  [[ -z "$p" ]] && continue
  GLFLAGS="$GLFLAGS --extra-cflags=-I$p/include --extra-ldflags=-L$p/lib"
  CPATH="${CPATH:+$CPATH:}$p/include"
  LIBRARY_PATH="${LIBRARY_PATH:+$LIBRARY_PATH:}$p/lib"
done
if [[ -n "$VIRGL_PREFIX" ]]; then
  GLFLAGS="--extra-cflags=-I$VIRGL_PREFIX/include --extra-ldflags=-L$VIRGL_PREFIX/lib $GLFLAGS"
  CPATH="$VIRGL_PREFIX/include:$CPATH"
  LIBRARY_PATH="$VIRGL_PREFIX/lib:$LIBRARY_PATH"
fi
export CPATH LIBRARY_PATH
# Only enable the GL/virgl stack when accelerated virglrenderer is available.
# Without it (GL_ACCEL=0) build a plain HVF QEMU — enabling virglrenderer with no
# usable virglrenderer would fail configure.
if [[ "$GL_ACCEL" == "1" ]]; then
  echo "==> Building with ANGLE-accelerated virglrenderer (Metal-backed virtio-gpu)"
  GL_CONFIGURE=(--enable-opengl --enable-virglrenderer)
else
  echo "==> Building WITHOUT accelerated virtio-gpu (HVF + 2D only)"
  GL_CONFIGURE=(--disable-virglrenderer)
  GLFLAGS=""
fi
# vee does not use the apple-gfx device, and the macOS 27 SDK no longer has the
# ParavirtualizedGraphics types it needs, hence --disable-pvg.
# Homebrew prefixes contain no spaces, so word-splitting $GLFLAGS is intentional.
# shellcheck disable=SC2086
./configure \
  --prefix=/usr/local \
  --target-list=aarch64-softmmu \
  --enable-cocoa \
  "${GL_CONFIGURE[@]}" \
  --enable-hvf \
  --enable-slirp \
  --enable-curl \
  --enable-spice-protocol \
  --disable-pvg \
  --disable-docs \
  --disable-debug-info \
  $GLFLAGS

echo "==> Building"
make -j"$JOBS"
STAGE="$WORK/stage"
rm -rf "$STAGE"
make install DESTDIR="$STAGE"

echo "==> Assembling bundle"
BUNDLE="$WORK/bundle"
rm -rf "$BUNDLE"
mkdir -p "$BUNDLE/bin" "$BUNDLE/lib" "$BUNDLE/share"
cp "$STAGE/usr/local/bin/qemu-system-aarch64" "$BUNDLE/bin/"
# datadir (pc-bios, keymaps, and the decompressed edk2 aarch64 firmware).
cp -R "$STAGE/usr/local/share/qemu" "$BUNDLE/share/qemu"

# Ensure the edk2 ARM firmware vee probes for is present and decompressed.
for fw in edk2-aarch64-code edk2-arm-vars; do
  if [[ -f "$BUNDLE/share/qemu/${fw}.fd.bz2" && ! -f "$BUNDLE/share/qemu/${fw}.fd" ]]; then
    bunzip2 -k "$BUNDLE/share/qemu/${fw}.fd.bz2"
  fi
done

echo "==> qemu-system-aarch64 links virglrenderer from: $(otool -L "$BUNDLE/bin/qemu-system-aarch64" | grep -o '[^ ]*virglrenderer[^ ]*' || echo none)"
echo "==> Bundling dylibs (dylibbundler) and fixing rpaths"
dylibbundler --overwrite-files --bundle-deps --create-dir \
  --fix-file "$BUNDLE/bin/qemu-system-aarch64" \
  --dest-dir "$BUNDLE/lib" \
  --install-path "@loader_path/../lib"

# ANGLE is loaded lazily: epoxy dlopens libEGL.dylib/libGLESv2.dylib at the
# first EGL call, so dylibbundler's link-time walk never sees them. Ship them
# next to the other dylibs — the bundle's lib/ dir is on the loader path.
ANGLE="$(brew --prefix startergo/angle/angle 2>/dev/null || brew --prefix angle 2>/dev/null || true)"
if [[ -n "$ANGLE" && -f "$ANGLE/lib/libEGL.dylib" ]]; then
  cp "$ANGLE/lib/libEGL.dylib" "$ANGLE/lib/libGLESv2.dylib" "$BUNDLE/lib/"
fi

# Venus runs in virgl_render_server, which virglrenderer spawns on the first
# Venus context. Its compiled-in path points into the build machine's Homebrew
# cellar, so ship it in libexec/ and have vee pass RENDER_SERVER_EXEC_PATH.
VIRGL="${VIRGL_PREFIX:-$(brew --prefix startergo/virglrenderer/virglrenderer 2>/dev/null || true)}"
if [[ -n "$VIRGL" && -x "$VIRGL/libexec/virgl_render_server" ]]; then
  mkdir -p "$BUNDLE/libexec"
  cp "$VIRGL/libexec/virgl_render_server" "$BUNDLE/libexec/"
  chmod u+w "$BUNDLE/libexec/virgl_render_server"
  dylibbundler --overwrite-files --bundle-deps \
    --fix-file "$BUNDLE/libexec/virgl_render_server" \
    --dest-dir "$BUNDLE/lib" \
    --install-path "@loader_path/../lib"
  echo "==> virgl_render_server links:"
  otool -L "$BUNDLE/libexec/virgl_render_server"
  echo "==> Vulkan names virglrenderer may dlopen:"
  strings "$BUNDLE/lib/libvirglrenderer.1.dylib" | grep -iE 'vulkan|moltenvk' | grep -iE '\.dylib|\.so' || true
else
  echo "warning: no virgl_render_server in the virglrenderer keg; Venus will not work" >&2
fi

# MoltenVK for Venus/Vulkan: copy the dylib + an ICD manifest the guest-facing
# host Vulkan loader can find relative to the bundle.
#
# Venus only offers guests VK_KHR_swapchain when the host driver imports
# sync-file semaphores (an fd of -1 meaning "already signaled"). Upstream
# MoltenVK has no VK_KHR_external_semaphore_fd; UTM's fork implements that
# import, dma-buf image import, geometry shaders and transform feedback
# (which DXVK needs). Build the fork at a pinned commit;
# VEE_MOLTENVK_UTM=0 ships Homebrew's molten-vk instead.
MVK_DYLIB=""
if [[ "${VEE_MOLTENVK_UTM:-1}" == "1" ]]; then
  MVK_REF="${VEE_MOLTENVK_REF:-b5680e33d7dca891667adea0b4c35ffe905d1a66}"
  echo "==> Building MoltenVK (utmapp/MoltenVK @ ${MVK_REF:0:12})"
  MVK_SRC="$WORK/moltenvk"
  rm -rf "$MVK_SRC"
  git clone --filter=blob:none https://github.com/utmapp/MoltenVK.git "$MVK_SRC"
  git -C "$MVK_SRC" checkout --quiet "$MVK_REF"
  # With a residency set, MoltenVK released a destroyed resource and dropped it
  # from the set at once, so GPU work whose descriptors still referenced it
  # aborted with an Invalid Resource error (vkd3d-proton leaves such stale
  # descriptors). The patch defers both until earlier command buffers complete.
  #
  # moltenvk-int64-atomic-min-max.patch reports shaderBufferInt64Atomics where
  # Metal has 64-bit atomic min and max (Apple9, or Apple8 with Mac2); it needs
  # the matching SPIRV-Cross patch below. moltenvk-draw-indirect-count.patch
  # implements vkCmdDraw*IndirectCount, which MoltenVK left empty.
  # moltenvk-depth-clip-enable.patch reports an extension that DXVK requires.
  # moltenvk-compile-as-msl30-first.patch shortens shader compiles.
  #
  # moltenvk-indirect-count-before-render-pass.patch clamps indirect-count draws
  # before their render pass, so they need not restart it.
  # moltenvk-rebind-descriptor-sets.patch and
  # moltenvk-dispatch-indirect-barrier.patch fix dispatches that read the wrong
  # buffers or run too early. moltenvk-dispatch-indirect-limit.patch drops
  # dispatches large enough to hang the GPU.
  # moltenvk-retry-compute-without-optimizer.patch rescues compute shaders that
  # crash Metal's compiler.
  # moltenvk-pipeline-cache-format.patch serializes the shader options that
  # these patches add, so cached shaders match again, and tags the cache with a
  # vee format number. moltenvk-draw-index.patch passes gl_DrawID to vertex
  # shaders; it needs spirv-cross-msl-draw-index.patch below.
  MVK_PATCH_APPLIED=""
  for MVK_PATCH in "$SCRIPT_DIR/patches/moltenvk-utm-deferred-release.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-int64-atomic-min-max.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-draw-indirect-count.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-depth-clip-enable.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-compile-as-msl30-first.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-indirect-count-before-render-pass.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-rebind-descriptor-sets.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-dispatch-indirect-barrier.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-dispatch-indirect-limit.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-retry-compute-without-optimizer.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-pipeline-cache-format.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-draw-index.patch" \
                   "$SCRIPT_DIR/patches/moltenvk-mipmapped-texture-atomics.patch"; do
    [[ -f "$MVK_PATCH" ]] || continue
    echo "==> Applying $(basename "$MVK_PATCH") to MoltenVK"
    patch -d "$MVK_SRC" -p1 --no-backup-if-mismatch < "$MVK_PATCH"
    MVK_PATCH_APPLIED="${MVK_PATCH_APPLIED:+$MVK_PATCH_APPLIED }$MVK_PATCH"
    mkdir -p "$OUT"
    cp "$MVK_PATCH" "$OUT/"
  done
  # UTM's SPIRV-Cross fork emits invalid MSL for robust loads of structs and
  # bounds-checks buffer-device-address accesses; patch it before
  # fetchDependencies builds it into MoltenVK (via --spirv-cross-root; the
  # script ignores a SPIRV_CROSS_ROOT environment variable).
  # The int64 patch translates 64-bit atomic min and max on buffers to Metal;
  # the copy-object patch fixes "*arr[i] = x" for stores through a copied
  # access-chain pointer. The color-depth patch keeps the colors of textures that
  # DXVK's Direct3D 9 shaders sample both plainly and with a depth comparison.
  # The workgroup patch declares gl_WorkGroupSize for the loop that zeroes
  # shared memory in DXVK's Direct3D 11 compute shaders.
  # The single-exit-loops patch adds the option that MoltenVK's optimizer-off
  # retry uses, because Metal loses threads that break out of a loop there.
  # The draw-index patch reads gl_DrawID from a buffer that MoltenVK binds.
  SPVC_PATCH=""
  for p in "$SCRIPT_DIR/patches/spirv-cross-utm-msl-robust-access.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-int64-atomic-min-max.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-copy-object-access-chain.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-color-depth-images.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-workgroup-zero-init.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-single-exit-loops.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-draw-index.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-buffer-offset-wrap.patch" \
           "$SCRIPT_DIR/patches/spirv-cross-msl-coherent-access.patch"; do
    if [[ -f "$p" ]]; then SPVC_PATCH="${SPVC_PATCH:+$SPVC_PATCH }$p"; fi
  done
  SPVC_ROOT=""
  if [[ -n "$SPVC_PATCH" ]]; then
    SPVC_SRC="$WORK/spirv-cross"
    SPVC_REV=$(cat "$MVK_SRC/ExternalRevisions/SPIRV-Cross_repo_revision")
    rm -rf "$SPVC_SRC"
    git clone --filter=blob:none https://github.com/utmapp/SPIRV-Cross.git "$SPVC_SRC"
    git -C "$SPVC_SRC" checkout --quiet "$SPVC_REV"
    mkdir -p "$OUT"
    for p in $SPVC_PATCH; do
      echo "==> Applying $(basename "$p") to SPIRV-Cross @ ${SPVC_REV:0:12}"
      patch -d "$SPVC_SRC" -p1 --no-backup-if-mismatch < "$p"
      cp "$p" "$OUT/"
    done
    SPVC_ROOT="$SPVC_SRC"
  fi
  ( cd "$MVK_SRC" && ./fetchDependencies --macos ${SPVC_ROOT:+--spirv-cross-root "$SPVC_ROOT"} && make macos )
  MVK_DYLIB="$MVK_SRC/Package/Release/MoltenVK/dynamic/dylib/macOS/libMoltenVK.dylib"
  [[ -f "$MVK_DYLIB" ]] || MVK_DYLIB="$MVK_SRC/Package/Latest/MoltenVK/dynamic/dylib/macOS/libMoltenVK.dylib"
  [[ -f "$MVK_DYLIB" ]] || { echo "error: MoltenVK build produced no libMoltenVK.dylib" >&2; exit 1; }
else
  MVK="$(brew --prefix molten-vk 2>/dev/null || true)"
  [[ -n "$MVK" && -f "$MVK/lib/libMoltenVK.dylib" ]] && MVK_DYLIB="$MVK/lib/libMoltenVK.dylib"
fi
if [[ -n "$MVK_DYLIB" ]]; then
  cp "$MVK_DYLIB" "$BUNDLE/lib/libMoltenVK.dylib"
  install_name_tool -id "@rpath/libMoltenVK.dylib" "$BUNDLE/lib/libMoltenVK.dylib" 2>/dev/null || true
  # virgl_render_server dlopens the Vulkan loader by name (libvulkan.1.dylib).
  # vee ships no loader; MoltenVK exports the same entry points, so point the
  # loader name at it.
  ln -sf libMoltenVK.dylib "$BUNDLE/lib/libvulkan.1.dylib"
  mkdir -p "$BUNDLE/share/vulkan/icd.d"
  cat > "$BUNDLE/share/vulkan/icd.d/MoltenVK_icd.json" <<'JSON'
{ "file_format_version": "1.0.0", "ICD": { "library_path": "../../../lib/libMoltenVK.dylib", "api_version": "1.2.0" } }
JSON
fi

echo "==> Collecting third-party licenses"
# Everything in lib/ besides QEMU is separately licensed; ship each license
# text, and list each Homebrew source tarball for the release to attach.
mkdir -p "$OUT"
VIRGL_SRC="${VIRGL_SRC:-}" VIRGL_REF="${VIRGL_REF:-}" VIRGL_PATCH="${VIRGL_PATCH_APPLIED:-}" \
MVK_SRC="${MVK_SRC:-}" MVK_REF="${MVK_REF:-}" \
SPVC_SRC="${SPVC_ROOT:-}" SPVC_REV="${SPVC_REV:-}" \
MVK_PATCH="${MVK_PATCH_APPLIED:-}" SPVC_PATCH="${SPVC_ROOT:+$SPVC_PATCH}" \
  bash "$SCRIPT_DIR/bundle-licenses-macos.sh" "$BUNDLE" "$OUT/third-party-sources-darwin-arm64.txt"

echo "==> Code signing (ad-hoc) with hypervisor entitlement"
ENTITLEMENTS="$REPO_ROOT/internal/qemubin/qemu-entitlements.plist"
# Sign dylibs first, then the main binary last (so its signature stays valid).
find "$BUNDLE/lib" -name '*.dylib' -exec codesign --force --sign - --timestamp=none {} \;
if [[ -f "$BUNDLE/libexec/virgl_render_server" ]]; then
  codesign --force --sign - --timestamp=none "$BUNDLE/libexec/virgl_render_server"
fi
codesign --force --sign - --entitlements "$ENTITLEMENTS" --timestamp=none \
  "$BUNDLE/bin/qemu-system-aarch64"
codesign --verify --verbose "$BUNDLE/bin/qemu-system-aarch64"

echo "==> Writing GPLv2 compliance files (COPYING + SOURCE.txt)"
# QEMU is GPLv2-only; publishing this bundle distributes QEMU binaries, so ship
# the license text and a corresponding-source pointer. This build links QEMU's
# GL stack against the startergo tap's virglrenderer 1.x + ANGLE (Metal), and
# carries exactly one source modification (the egl-helpers.c cast above) —
# recorded in QEMU_PATCHES so SOURCE.txt discloses it, and published as a
# patch-file asset (see PATCH_FILE above) on the release page.
QEMU_PATCHES="${VENUS_PATCHED:+the Venus blob-alignment patch (qemu-${QEMU_VERSION}-venus-blob-alignment.patch on the release page); }${PACING_PATCHED:+the display pacing patch (qemu-${QEMU_VERSION}-display-pacing.patch on the release page); }${NOAPPNAP_PATCHED:+the App Nap opt-out patch (qemu-${QEMU_VERSION}-cocoa-no-app-nap.patch on the release page); }${SUBREGION_PATCHED:+the HVF blob subregion patch (qemu-${QEMU_VERSION}-hvf-blob-subregion.patch on the release page); }${ENTRIES_PATCHED:+the backing entries patch (qemu-${QEMU_VERSION}-virtio-gpu-backing-entries.patch on the release page); }${QOS_PATCHED:+the QoS boost patch (qemu-${QEMU_VERSION}-qos-boost.patch on the release page); }one-line cast in ui/egl-helpers.c (EGLNativeDisplayType -> void* through uintptr_t, for ANGLE's int-typed native display on macOS), published as qemu-${QEMU_VERSION}-macos-egl-helpers.patch on the release page; links against virglrenderer 1.x + ANGLE (GLES->Metal) from the startergo Homebrew taps for accelerated virtio-gpu on macOS" \
RELEASE_TAG="qemu-${QEMU_VERSION}-${VEE_SUFFIX}" \
  bash "$SCRIPT_DIR/qemu-bundle-license.sh" "$BUNDLE" "$WORK/qemu-${QEMU_VERSION}" "$QEMU_VERSION" \
    --target-list=aarch64-softmmu --enable-cocoa --enable-opengl --enable-virglrenderer \
    --enable-hvf --enable-slirp --enable-curl --enable-spice-protocol --disable-pvg --disable-docs --disable-debug-info

echo "==> Packaging $ASSET.tar.gz"
mkdir -p "$OUT"
( cd "$BUNDLE" && tar czf "$OUT/$ASSET.tar.gz" bin lib share $([[ -d libexec ]] && echo libexec) )
( cd "$OUT" && shasum -a 256 "$ASSET.tar.gz" | tee "$ASSET.tar.gz.sha256" )

# INSTALL_LOCAL=1 drops the freshly built bundle straight into ~/.vee so vee
# uses it immediately — no GitHub release, no version.go edit. qemubin's
# resolveSystemQemu prefers the non-versioned ~/.vee/bin/<binary> over Homebrew,
# so this is the fast path for testing a local build on the same machine.
if [[ "${INSTALL_LOCAL:-0}" == "1" ]]; then
  VEE_ROOT="${VEE_ROOT:-$HOME/.vee}"
  echo "==> Installing locally into $VEE_ROOT (INSTALL_LOCAL=1)"
  mkdir -p "$VEE_ROOT"
  ( cd "$VEE_ROOT" && tar xzf "$OUT/$ASSET.tar.gz" )
  echo "    Installed $VEE_ROOT/bin/qemu-system-aarch64 — vee will pick it up automatically."
fi

echo "==> Done. Asset: $OUT/$ASSET.tar.gz"
echo "    For a one-machine local install, re-run with INSTALL_LOCAL=1 (drops the"
echo "    bundle into ~/.vee; no release needed)."
echo "    To publish for all users, update internal/qemubin/version.go:"
echo "      PinnedVersion = \"qemu-${QEMU_VERSION}-${VEE_SUFFIX}\""
echo "      Checksums[\"darwin-arm64\"] = \"$(cut -d' ' -f1 "$OUT/$ASSET.tar.gz.sha256")\""
