package vm

import "fmt"

// SetMemory updates the VM's configured memory size (e.g. "10G"). Takes
// effect the next time the VM starts.
func SetMemory(memory string) ConfigChange {
	return func(cfg *VMConfig) error {
		if memory == "" {
			return fmt.Errorf("memory must not be empty")
		}
		cfg.Memory = memory
		return nil
	}
}

// SetCPUs updates the VM's configured vCPU count. Takes effect the next time
// the VM starts.
func SetCPUs(cpus int) ConfigChange {
	return func(cfg *VMConfig) error {
		if cpus <= 0 {
			return fmt.Errorf("cpus must be positive, got %d", cpus)
		}
		cfg.CPUs = cpus
		return nil
	}
}

// SetNICMode updates the VM's NIC mode ("user" or "bridge") and, for bridge
// mode, the bridge interface. Takes effect the next time the VM starts.
func SetNICMode(mode, bridge string) ConfigChange {
	return func(cfg *VMConfig) error {
		if mode != "user" && mode != "bridge" {
			return fmt.Errorf("nic mode must be %q or %q, got %q", "user", "bridge", mode)
		}
		cfg.NIC.Mode = mode
		if mode == "bridge" {
			if bridge == "" {
				bridge = "br0"
			}
			cfg.NIC.Bridge = bridge
		}
		return nil
	}
}
