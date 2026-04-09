package runtime

import "testing"

func TestMergeRuntimeEnvOverrideWins(t *testing.T) {
	got := mergeRuntimeEnv([]string{"A=1", "B=2"}, []string{"B=3", "C=4"})
	want := []string{"A=1", "B=3", "C=4"}
	if len(got) != len(want) {
		t.Fatalf("mergeRuntimeEnv length = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("mergeRuntimeEnv[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSplitKV(t *testing.T) {
	k, v, ok := splitKV("KEY=value")
	if !ok || k != "KEY" || v != "value" {
		t.Fatalf("splitKV valid parse failed: (%q,%q,%v)", k, v, ok)
	}
	_, _, ok = splitKV("INVALID")
	if ok {
		t.Fatal("splitKV should reject invalid entry")
	}
}
