package debugtrace

// SetupScript installs the debugging tools with the guest's package manager.
const SetupScript = `set -e
if command -v dnf >/dev/null; then sudo -n dnf install -y perf gdb strace
elif command -v apt-get >/dev/null; then sudo -n apt-get update && sudo -n env DEBIAN_FRONTEND=noninteractive apt-get install -y gdb strace systemd-coredump $(. /etc/os-release; [ "$ID" = debian ] && echo linux-perf || echo linux-tools-generic)
elif command -v pacman >/dev/null; then sudo -n pacman -S --needed --noconfirm perf gdb strace
else echo "no dnf, apt-get or pacman in this guest" >&2; exit 1
fi`
