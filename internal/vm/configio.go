package vm

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"

	"github.com/Benehiko/vee/internal/backend"
)

func (m *Manager) ExportConfig(name string) ([]byte, error) {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return nil, err
	}
	return yaml.Marshal(cfg)
}

func (m *Manager) ImportConfig(name string, data []byte) error {
	current, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	cfg, err := decodeConfig(data)
	if err != nil {
		return err
	}
	if cfg.Name == "" {
		cfg.Name = name
	}
	if cfg.Name != name {
		return fmt.Errorf("the file describes VM %q, not %q; a config cannot rename a VM", cfg.Name, name)
	}
	if !backend.Valid(backend.Name(cfg.Backend)) {
		return fmt.Errorf("unknown backend %q (valid: %q, %q)", cfg.Backend, backend.QEMU, backend.VZ)
	}
	if cfg.BackendName() != current.BackendName() {
		return fmt.Errorf("VM %q runs on the %s backend and cannot move to %s; create a new VM instead", name, current.BackendName(), cfg.BackendName())
	}
	if err := ValidateQemuEnv(cfg.QemuEnv); err != nil {
		return err
	}
	if cfg.CreatedAt.IsZero() {
		cfg.CreatedAt = current.CreatedAt
	}
	return m.saveConfig(cfg)
}

func decodeConfig(data []byte) (*VMConfig, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var cfg VMConfig
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file holds no config")
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds more than one YAML document; give one config")
	}
	return &cfg, nil
}
