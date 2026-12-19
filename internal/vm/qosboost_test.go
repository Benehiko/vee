package vm

import (
	"slices"
	"testing"
	"time"
)

func TestSetQoSBoost(t *testing.T) {
	m := newTestManager(t)
	if err := m.saveConfig(&VMConfig{Name: "desk", Template: "desktop", CreatedAt: time.Now()}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	for _, on := range []bool{false, true} {
		if err := m.UpdateConfig("desk", SetQoSBoost(on)); err != nil {
			t.Fatalf("SetQoSBoost(%t): %v", on, err)
		}
		got, err := m.loadConfig("desk")
		if err != nil {
			t.Fatalf("reload config: %v", err)
		}
		if got.NoQoSBoost == on {
			t.Errorf("after SetQoSBoost(%t), NoQoSBoost = %t", on, got.NoQoSBoost)
		}
	}
}

func TestQoSBoostEnv(t *testing.T) {
	if env := qosBoostEnv(&VMConfig{}); env != nil {
		t.Errorf("qosBoostEnv with the boost on = %q, want none", env)
	}
	if env := qosBoostEnv(&VMConfig{NoQoSBoost: true}); !slices.Equal(env, []string{"VEE_QOS_BOOST=0"}) {
		t.Errorf("qosBoostEnv with the boost off = %q, want [VEE_QOS_BOOST=0]", env)
	}
}
