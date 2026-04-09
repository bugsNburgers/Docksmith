//go:build linux

package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// ExecOptions describes an isolated process execution request.
type ExecOptions struct {
	RootFS  string
	WorkDir string
	Env     []string
	Command []string
}

// ExecResult captures process outputs and exit status.
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// ExecIsolated executes a process inside a chroot-based Linux isolation boundary.
func ExecIsolated(opts ExecOptions) (ExecResult, error) {
	if len(opts.Command) == 0 {
		return ExecResult{}, errors.New("isolated execution requires a command")
	}
	if strings.TrimSpace(opts.RootFS) == "" {
		return ExecResult{}, errors.New("isolated execution requires a root filesystem path")
	}

	rootAbs, err := filepath.Abs(opts.RootFS)
	if err != nil {
		return ExecResult{}, fmt.Errorf("resolve root filesystem %q: %w", opts.RootFS, err)
	}
	rootInfo, err := os.Stat(rootAbs)
	if err != nil {
		return ExecResult{}, fmt.Errorf("stat root filesystem %q: %w", rootAbs, err)
	}
	if !rootInfo.IsDir() {
		return ExecResult{}, fmt.Errorf("root filesystem %q is not a directory", rootAbs)
	}

	workDir := opts.WorkDir
	if strings.TrimSpace(workDir) == "" {
		workDir = "/"
	}
	if !strings.HasPrefix(workDir, "/") {
		workDir = "/" + workDir
	}

	cmd := exec.Command(opts.Command[0], opts.Command[1:]...)
	cmd.Dir = workDir
	cmd.Env = mergeEnv(os.Environ(), opts.Env)
	cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: rootAbs}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err = cmd.Run()
	result := ExecResult{
		ExitCode: 0,
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
	}

	if err == nil {
		return result, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, nil
	}
	if errors.Is(err, syscall.EPERM) {
		return ExecResult{}, fmt.Errorf("linux isolation requires CAP_SYS_CHROOT or root privileges: %w", err)
	}

	return ExecResult{}, fmt.Errorf("start isolated command: %w", err)
}

func mergeEnv(base []string, overrides []string) []string {
	merged := make(map[string]string, len(base)+len(overrides))
	for _, entry := range base {
		if k, v, ok := splitEnv(entry); ok {
			merged[k] = v
		}
	}
	for _, entry := range overrides {
		if k, v, ok := splitEnv(entry); ok {
			merged[k] = v
		}
	}

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+merged[k])
	}
	return out
}

func splitEnv(entry string) (string, string, bool) {
	parts := strings.SplitN(entry, "=", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	key := strings.TrimSpace(parts[0])
	if key == "" {
		return "", "", false
	}
	return key, parts[1], true
}
