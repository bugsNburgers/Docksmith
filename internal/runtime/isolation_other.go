//go:build !linux

package runtime

import "errors"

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

// ExecIsolated returns a clear error on unsupported platforms.
func ExecIsolated(opts ExecOptions) (ExecResult, error) {
	_ = opts
	return ExecResult{}, errors.New("linux isolation primitive is unsupported on this OS")
}
