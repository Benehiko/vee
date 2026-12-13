package vm

// ConfigChange edits a VM's config in memory. It returns an error, and leaves
// the config alone, when the change does not fit the VM.
type ConfigChange func(*VMConfig) error

// UpdateConfig applies changes in order to the named VM's config and saves it
// once. When any change fails, none is saved.
func (m *Manager) UpdateConfig(name string, changes ...ConfigChange) error {
	cfg, err := m.loadConfig(name)
	if err != nil {
		return err
	}
	for _, change := range changes {
		if err := change(cfg); err != nil {
			return err
		}
	}
	return m.saveConfig(cfg)
}
