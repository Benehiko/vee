package vm

import (
	"database/sql"
	"path/filepath"
	"testing"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/db"
	"github.com/Benehiko/vee/provider"
)

type dbTestProvider struct {
	cfg *provider.Config
	db  *sql.DB
}

func (p *dbTestProvider) Config() *provider.Config { return p.cfg }
func (p *dbTestProvider) Logger() *zap.Logger      { return zap.NewNop() }
func (p *dbTestProvider) DB() *sql.DB              { return p.db }

func newDBTestManager(t *testing.T) (*Manager, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "vee.db"), filepath.Join(dir, "vms"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return NewManager(&dbTestProvider{cfg: &provider.Config{StoragePath: filepath.Join(dir, "vms")}, db: d}), d
}

func assertExists(t *testing.T, m *Manager, name string, want bool) {
	t.Helper()
	got, err := m.Exists(name)
	if err != nil {
		t.Fatalf("Exists(%q): %v", name, err)
	}
	if got != want {
		t.Errorf("Exists(%q) = %v, want %v", name, got, want)
	}
}

func TestExistsInDatabase(t *testing.T) {
	m, _ := newDBTestManager(t)
	assertExists(t, m, "mac", false)
	if err := m.SaveConfig(&VMConfig{Name: "mac", Template: "macos"}); err != nil {
		t.Fatal(err)
	}
	assertExists(t, m, "mac", true)
	assertExists(t, m, "other", false)
}

func TestExistsInYAML(t *testing.T) {
	m := newTestManager(t)
	assertExists(t, m, "mac", false)
	if err := m.SaveConfig(&VMConfig{Name: "mac", Template: "macos"}); err != nil {
		t.Fatal(err)
	}
	assertExists(t, m, "mac", true)
}

func TestExistsReportsADatabaseFailure(t *testing.T) {
	m, d := newDBTestManager(t)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Exists("mac"); err == nil {
		t.Error("Exists on a closed database returned no error; a caller would take the VM as absent")
	}
}

func TestLoadConfigNotFoundMessage(t *testing.T) {
	m, _ := newDBTestManager(t)
	_, err := m.LoadConfig("ghost")
	if err == nil || err.Error() != `VM "ghost" not found` {
		t.Errorf("LoadConfig of a missing VM = %v, want the error text VM \"ghost\" not found", err)
	}
}
