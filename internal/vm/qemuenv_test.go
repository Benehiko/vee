package vm

import "testing"

func TestValidateQemuEnv(t *testing.T) {
	if err := ValidateQemuEnv([]string{"A=1", "LD_LIBRARY_PATH=/x:/y", "EMPTY="}); err != nil {
		t.Fatalf("valid env rejected: %v", err)
	}
	for _, bad := range []string{"NOEQUALS", "=value", "A=b\x00c"} {
		if err := ValidateQemuEnv([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestMergeQemuEnv(t *testing.T) {
	got, err := MergeQemuEnv(
		[]string{"A=1", "B=2", "C=3"},
		[]string{"B=20", "D=4", "A="},
		[]string{"C"},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"A=", "B=20", "D=4"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if _, err := MergeQemuEnv(nil, []string{"NOEQUALS"}, nil); err == nil {
		t.Error("set entry without '=' accepted")
	}
	if _, err := MergeQemuEnv(nil, nil, []string{"A=1"}); err == nil {
		t.Error("unset key with '=' accepted")
	}
}
