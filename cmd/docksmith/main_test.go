package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/image"
	"docksmith/internal/layer"
	"docksmith/internal/store"
)

func TestBuildCommandOutputFlowIntegration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	paths, err := store.OpenDefault()
	if err != nil {
		t.Fatalf("store.OpenDefault() error = %v", err)
	}

	baseRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(baseRoot, "base.txt"), []byte("base"), 0o644)
	baseTar, err := layer.CreateDeltaTar(baseRoot, []string{"base.txt"})
	if err != nil {
		t.Fatalf("layer.CreateDeltaTar() error = %v", err)
	}
	baseDigest, _, err := layer.StoreLayerTar(paths, baseTar)
	if err != nil {
		t.Fatalf("layer.StoreLayerTar() error = %v", err)
	}
	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
		Layers:  []image.ManifestLayer{{Digest: baseDigest, Size: int64(len(baseTar)), CreatedBy: "seed"}},
	})
	if err != nil {
		t.Fatalf("image.WriteManifest() error = %v", err)
	}

	contextDir := t.TempDir()
	mustWriteFile(t, filepath.Join(contextDir, "Docksmithfile"), []byte("FROM base\nCOPY file.txt /app/file.txt\n"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "file.txt"), []byte("hello"), 0o644)

	output, err := captureStdout(func() error {
		return run([]string{"build", "-t", "demo:latest", contextDir})
	})
	if err != nil {
		t.Fatalf("run(build) error = %v", err)
	}

	if !strings.Contains(output, "Step 1/2 FROM base") {
		t.Fatalf("missing FROM step line in output:\n%s", output)
	}
	if !strings.Contains(output, "Step 2/2 COPY file.txt /app/file.txt [CACHE MISS]") {
		t.Fatalf("missing COPY cache status line in output:\n%s", output)
	}
	if !strings.Contains(output, "Build succeeded demo:latest sha256:") {
		t.Fatalf("missing final success summary in output:\n%s", output)
	}
}

func captureStdout(fn func() error) (string, error) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stdout = w
	defer func() {
		os.Stdout = old
	}()

	runErr := fn()
	_ = w.Close()
	data, readErr := io.ReadAll(r)
	_ = r.Close()
	if readErr != nil {
		return "", readErr
	}
	return string(data), runErr
}

func mustWriteFile(t *testing.T, path string, data []byte, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}
