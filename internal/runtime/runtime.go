package runtime

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"docksmith/internal/image"
	"docksmith/internal/layer"
	"docksmith/internal/store"
)

// Options contains the CLI inputs for runtime execution.
type Options struct {
	ImageRef string
	Env      []string
	Cmd      []string
}

// RunProcessInRoot is the runtime-facing wrapper around the shared isolation primitive.
func RunProcessInRoot(rootFS string, workDir string, env []string, command []string) (ExecResult, error) {
	return ExecIsolated(ExecOptions{
		RootFS:  rootFS,
		WorkDir: workDir,
		Env:     env,
		Command: command,
	})
}

// Run is wired from the CLI and will be implemented in later prompts.
func Run(opts Options) error {
	paths, err := store.OpenDefault()
	if err != nil {
		return err
	}

	name, tag, err := store.ParseImageRef(opts.ImageRef)
	if err != nil {
		return err
	}

	manifestPath, err := store.ImageManifestPath(paths, name, tag)
	if err != nil {
		return err
	}
	manifest, err := image.ReadManifest(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("image %q not found in local store", opts.ImageRef)
		}
		return err
	}

	root, err := os.MkdirTemp("", "docksmith-run-root-*")
	if err != nil {
		return fmt.Errorf("create runtime root: %w", err)
	}
	defer os.RemoveAll(root)

	for _, l := range manifest.Layers {
		layerPath, err := store.LayerTarPath(paths, l.Digest)
		if err != nil {
			return err
		}
		bytes, err := os.ReadFile(layerPath)
		if err != nil {
			return fmt.Errorf("read layer %q: %w", l.Digest, err)
		}
		if err := layer.ExtractTar(root, bytes); err != nil {
			return fmt.Errorf("extract layer %q: %w", l.Digest, err)
		}
	}

	command := opts.Cmd
	if len(command) == 0 {
		command = append([]string(nil), manifest.Config.Cmd...)
	}
	if len(command) == 0 {
		return errors.New("no runtime command provided and image CMD is empty")
	}

	workDir := manifest.Config.WorkingDir
	if strings.TrimSpace(workDir) == "" {
		workDir = "/"
	}

	env := mergeRuntimeEnv(manifest.Config.Env, opts.Env)
	result, err := RunProcessInRoot(root, workDir, env, command)
	if err != nil {
		return err
	}
	if result.Stdout != "" {
		fmt.Fprint(os.Stdout, result.Stdout)
	}
	if result.Stderr != "" {
		fmt.Fprint(os.Stderr, result.Stderr)
	}
	fmt.Fprintf(os.Stdout, "exit code: %d\n", result.ExitCode)
	if result.ExitCode != 0 {
		return fmt.Errorf("command exited with code %d", result.ExitCode)
	}
	return nil
}

func mergeRuntimeEnv(base []string, overrides []string) []string {
	merged := make(map[string]string, len(base)+len(overrides))
	for _, e := range base {
		k, v, ok := splitKV(e)
		if ok {
			merged[k] = v
		}
	}
	for _, e := range overrides {
		k, v, ok := splitKV(e)
		if ok {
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

func splitKV(entry string) (string, string, bool) {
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
