package vm

import (
	"fmt"
	"strings"

	"github.com/Benehiko/vee/internal/backend"
)

// ValidateQemuEnv checks qemu_env entries are KEY=VALUE with a non-empty key
// and no NUL bytes, so a malformed entry fails with its value in the error
// rather than being silently dropped by the OS.
func ValidateQemuEnv(env []string) error {
	for _, e := range env {
		k, _, ok := strings.Cut(e, "=")
		if !ok || k == "" || strings.ContainsAny(e, "\x00") {
			return fmt.Errorf("qemu_env entry %q: want KEY=VALUE", e)
		}
	}
	return nil
}

// MergeQemuEnv returns env with each KEY=VALUE in set added, or replacing the
// entry with the same KEY, and each KEY in unset removed. Entries keep their
// order; new keys go at the end.
func MergeQemuEnv(env, set, unset []string) ([]string, error) {
	if err := ValidateQemuEnv(set); err != nil {
		return nil, err
	}
	drop := make(map[string]bool, len(unset))
	for _, k := range unset {
		if k == "" || strings.Contains(k, "=") {
			return nil, fmt.Errorf("qemu_env key %q: want a name without '='", k)
		}
		drop[k] = true
	}
	out := make([]string, 0, len(env)+len(set))
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		if !drop[k] {
			out = append(out, e)
		}
	}
	for _, s := range set {
		k, _, _ := strings.Cut(s, "=")
		replaced := false
		for i, e := range out {
			if ek, _, _ := strings.Cut(e, "="); ek == k {
				out[i] = s
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, s)
		}
	}
	return out, nil
}

// SetQemuEnv applies set and unset (see MergeQemuEnv) to the named VM's
// qemu_env and saves it. The change takes effect on the VM's next start.
func (m *Manager) SetQemuEnv(name string, set, unset []string) ([]string, error) {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return nil, err
	}
	env, err := MergeQemuEnv(cfg.QemuEnv, set, unset)
	if err != nil {
		return nil, err
	}
	if len(env) > 0 && cfg.BackendName() != backend.QEMU {
		return nil, fmt.Errorf("qemu_env needs the %s backend (this VM uses %s)", backend.QEMU, cfg.BackendName())
	}
	cfg.QemuEnv = env
	if err := m.saveConfig(cfg); err != nil {
		return nil, err
	}
	return env, nil
}
