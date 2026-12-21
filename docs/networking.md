# Networking

vee gives each QEMU VM one virtio-net NIC in one of two modes:

- `user` (the default): QEMU's built-in user-mode NAT (slirp). It needs no
  host setup. The guest sits at `10.0.2.15` behind a private NAT, and vee
  reaches its SSH server through a loopback port forward.
- `bridge`: a tap device on a host bridge (Linux only). On other hosts vee
  falls back to user mode and logs a warning.

Set the mode with `vee create --nic-mode` or `vee config <name> --nic-mode`.

## IPv6 in user mode

slirp forwards guest traffic from QEMU's main loop, the same thread that runs
the display, the disks and the QMP control socket. It sends guest UDP with a
plain `sendto()` on a host socket. When the host has no IPv6 route, a guest
IPv6 UDP send should fail at once, but on some hosts it blocks instead. One
example is macOS with a network extension such as a VPN client that filters
sockets. A blocked send stalls the main loop, and the whole VM freezes: the
display stops, SSH resets, and `vee stop` times out on QMP until the process
is killed with `vee stop --force`.

To avoid this, vee turns slirp's IPv6 stack off (`ipv6=off` on the netdev)
unless the host has a global unicast IPv6 address. Loopback, link-local and
unique local (`fc00::/7`) addresses do not count; VPN overlays and home routers
often hand those out without any route to the internet. With IPv6 off, slirp
sends no router advertisements, so the guest configures no IPv6 address and
uses IPv4 only. The SSH port forward is IPv4, so vee itself is unaffected.

vee makes the check each time the VM starts, so a laptop that moves between
networks gets the right setting on its next boot.

### Overriding the check

Set `nic.ipv6` in the VM's config to force the setting either way. Export it
with `vee config <vm> --export > <vm>.yaml`, add the field, and import it with
`vee config <vm> --import <vm>.yaml`:

```yaml
nic:
  mode: user
  ipv6: true   # always offer IPv6 to the guest; false always turns it off
```

The setting applies on the next start and has no effect in bridge mode.

### Guests created before this change

Older vee versions left slirp's IPv6 on. Restart such a VM under a newer vee
and slirp stops offering IPv6. If the guest has a static IPv6 configuration,
remove it as well; otherwise the guest keeps sending IPv6 packets, which slirp
now drops.
