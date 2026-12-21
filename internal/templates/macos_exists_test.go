package templates

import (
	"database/sql"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/vm"
	"github.com/Benehiko/vee/provider"
)

type yamlProvider struct{ cfg *provider.Config }

func (p *yamlProvider) Config() *provider.Config { return p.cfg }
func (p *yamlProvider) Logger() *zap.Logger      { return zap.NewNop() }
func (p *yamlProvider) DB() *sql.DB              { return nil }

func TestRefuseExistingVM(t *testing.T) {
	mgr := vm.NewManager(&yamlProvider{cfg: &provider.Config{StoragePath: t.TempDir()}})
	if err := refuseExistingVM(mgr, "mac"); err != nil {
		t.Fatalf("refuseExistingVM for a new name: %v", err)
	}
	if err := mgr.SaveConfig(&vm.VMConfig{Name: "mac", Template: "macos"}); err != nil {
		t.Fatal(err)
	}
	err := refuseExistingVM(mgr, "mac")
	if err == nil || !strings.Contains(err.Error(), `VM "mac" already exists`) {
		t.Errorf("refuseExistingVM for an existing VM = %v, want an already-exists error", err)
	}
}
