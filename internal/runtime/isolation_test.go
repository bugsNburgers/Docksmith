package runtime

import (
	"strings"
	"testing"
)

func TestExecIsolatedRequiresCommand(t *testing.T) {
	_, err := ExecIsolated(ExecOptions{RootFS: "/", Command: nil})
	if err == nil {
		t.Fatal("ExecIsolated() expected error for empty command")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "command") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecIsolatedRequiresRootFS(t *testing.T) {
	_, err := ExecIsolated(ExecOptions{Command: []string{"/bin/echo", "hi"}})
	if err == nil {
		t.Fatal("ExecIsolated() expected error for empty rootfs")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "root") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecIsolatedCapturesOutputAndExitCodeIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping integration check in short mode")
	}

	result, err := ExecIsolated(ExecOptions{
		RootFS:  "/",
		WorkDir: "/",
		Env:     []string{"DOCKSMITH_TEST_ENV=ok"},
		Command: []string{"/bin/sh", "-c", "printf %s \"$DOCKSMITH_TEST_ENV\"; echo oops >&2; exit 7"},
	})
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "privileges") || strings.Contains(strings.ToLower(err.Error()), "operation not permitted") {
			t.Skipf("skipping privileged isolation check: %v", err)
		}
		t.Fatalf("ExecIsolated() error = %v", err)
	}
	if result.ExitCode != 7 {
		t.Fatalf("ExitCode = %d, want 7", result.ExitCode)
	}
	if result.Stdout != "ok" {
		t.Fatalf("Stdout = %q, want %q", result.Stdout, "ok")
	}
	if !strings.Contains(result.Stderr, "oops") {
		t.Fatalf("Stderr = %q, want substring %q", result.Stderr, "oops")
	}
}
