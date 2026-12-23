{
  lib,
  qemu,
  fetchurl,
  apple-sdk_26,
  curl,
  libusb1,
  spice-protocol,
  angle,
  libepoxy,
  virglrenderer,
}:

(qemu.override {
  inherit libepoxy virglrenderer;
  apple-sdk_15 = apple-sdk_26;
  libdrm = null;
  libgbm = null;
  lzo = null;
  snappy = null;
  vde2 = null;

  curl =
    (curl.override {
      brotliSupport = false;
      gnutlsSupport = true;
      gssSupport = false;
      http3Support = false;
      opensslSupport = false;
      scpSupport = false;
    }).overrideAttrs
      (old: {
        configureFlags = old.configureFlags ++ [ "--with-ca-bundle=/etc/ssl/cert.pem" ];
      });

  hostCpuTargets = [ "aarch64-softmmu" ];
  openGLSupport = true;
  virglSupport = true;

  enableDocs = false;
  libiscsiSupport = false;
  rutabagaSupport = false;
  smartcardSupport = false;
  spiceSupport = false;
  usbredirSupport = false;
}).overrideAttrs
  (old: rec {
    version = "11.1.4";

    src = fetchurl {
      url = "https://download.qemu.org/qemu-${version}.tar.xz";
      sha256 = "2ec793f6eb71425797906837e05f7539df2ba580810d5bcfcbb06f2dc9b07458";
    };

    patches = old.patches ++ [
      ../scripts/patches/qemu-11.1.4-cocoa-gl.patch
      ../scripts/patches/qemu-11.1.4-venus-blob-alignment.patch
      ../scripts/patches/qemu-11.1.4-display-pacing.patch
      ../scripts/patches/qemu-11.1.4-cocoa-no-app-nap.patch
      ../scripts/patches/qemu-11.1.4-hvf-blob-subregion.patch
      ../scripts/patches/qemu-11.1.4-qos-boost.patch
      ../scripts/patches/qemu-11.1.4-virtio-gpu-backing-entries.patch
    ];

    postPatch = old.postPatch + ''
      substituteInPlace ui/egl-helpers.c \
        --replace-fail \
          'eglGetPlatformDisplayEXT(platform, native, NULL)' \
          'eglGetPlatformDisplayEXT(platform, (void *)(uintptr_t)native, NULL)'
    '';

    buildInputs = lib.filter (input: input != null) old.buildInputs ++ [
      angle
      libusb1
      spice-protocol
    ];

    configureFlags = old.configureFlags ++ [
      "--enable-slirp"
      "--enable-curl"
      "--enable-libusb"
      "--enable-spice-protocol"
      "--disable-pvg"
      "--disable-debug-info"
    ];

    separateDebugInfo = false;

    meta = old.meta // {
      description = "QEMU for aarch64 guests on macOS, with vee's patches";
      platforms = [ "aarch64-darwin" ];
    };
  })
