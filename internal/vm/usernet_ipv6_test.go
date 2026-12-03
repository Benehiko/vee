package vm

import "testing"

func TestUserNetIPv6(t *testing.T) {
	on, off := true, false
	hostV6 := func() bool { return true }
	hostNoV6 := func() bool { return false }
	tests := []struct {
		name       string
		configured *bool
		host       func() bool
		want       bool
	}{
		{"auto, host without global IPv6", nil, hostNoV6, false},
		{"auto, host with global IPv6", nil, hostV6, true},
		{"forced on", &on, hostNoV6, true},
		{"forced off", &off, hostV6, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := userNetIPv6(tt.configured, tt.host); got != tt.want {
				t.Errorf("userNetIPv6() = %v, want %v", got, tt.want)
			}
		})
	}
}
