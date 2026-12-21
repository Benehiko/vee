---
title: vee config
weight: 130
---

Edit an existing VM's configuration in an interactive TUI form, with options,
or by exporting it as YAML and importing an edited copy.

```
vee config [name]
```

- With a name, the editor opens immediately for that VM.
- Without a name, the VM list opens so you can navigate to the VM you want to edit.

With any option, vee makes the change directly and opens no form. Give as many
options as you like in one call: vee saves all of them, or none when one does
not fit the VM.

Changes take effect the next time the VM starts, except two that also reach a
running VM: `--gamepad`, and `--ssh-port` on user-mode NAT.

For a field no option covers, `--export` prints the whole config as YAML and
`--import` replaces it with an edited copy. See the
[VM config reference]({{< relref "/advanced/vm-yaml" >}}) for every field.

## Examples

```sh
# Edit a specific VM
vee config myvm

# Pick a VM from the list
vee config

# Open the VM window in full screen from its next start (--full-screen=false undoes it)
vee config myvm --full-screen

# Have macOS treat the VM as a game, so Game Mode turns on in full screen (macOS only)
vee config myvm --game-mode

# Leave QEMU's threads at their default priority, without vee's QoS boost (--qos-boost turns it back on)
vee config myvm --qos-boost=false

# Stop sharing the Mac's clipboard with the VM (--clipboard shares it again)
vee config myvm --clipboard=false

# Attach the Mac's game controller whenever the VM runs (--gamepad=false stops)
vee config myvm --gamepad

# Change several settings at once
vee config myvm --memory 16G --cpus 8 --audio --gamepad

# Edit a field no option covers: export, edit, import (- reads standard input)
vee config myvm --export > myvm.yaml
vee config myvm --import myvm.yaml
```

`vee config --help` lists every option.
