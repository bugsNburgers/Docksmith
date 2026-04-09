package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/image"
	"docksmith/internal/store"
)

func TestRunImagesPrintsTable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	paths, err := store.OpenDefault()
	if err != nil {
		t.Fatalf("store.OpenDefault() error = %v", err)
	}
	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "demo",
		Tag:     "latest",
		Digest:  "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
	})
	if err != nil {
		t.Fatalf("image.WriteManifest() error = %v", err)
	}

	output, err := captureStdoutMain(func() error { return runImages(nil) })
	if err != nil {
		t.Fatalf("runImages() error = %v", err)
	}
	if !strings.Contains(output, "Name") || !strings.Contains(output, "Tag") || !strings.Contains(output, "ID") || !strings.Contains(output, "Created") {
		t.Fatalf("table header missing in output:\n%s", output)
	}
	if !strings.Contains(output, "demo") || !strings.Contains(output, "latest") {
		t.Fatalf("image row missing expected values:\n%s", output)
	}
}

func TestRunRMIReportsMissingLayerWarnings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	paths, err := store.OpenDefault()
	if err != nil {
		t.Fatalf("store.OpenDefault() error = %v", err)
	}
	presentDigest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	missingDigest := "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	presentPath, err := store.LayerTarPath(paths, presentDigest)
	if err != nil {
		t.Fatalf("store.LayerTarPath() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(presentPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(presentPath, []byte("layer"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "demo",
		Tag:     "latest",
		Digest:  "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
		Layers: []image.ManifestLayer{
			{Digest: presentDigest, Size: 1, CreatedBy: "COPY a b"},
			{Digest: missingDigest, Size: 1, CreatedBy: "RUN true"},
		},
	})
	if err != nil {
		t.Fatalf("image.WriteManifest() error = %v", err)
	}

	output, err := captureStdoutMain(func() error { return runRMI([]string{"demo:latest"}) })
	if err != nil {
		t.Fatalf("runRMI() error = %v", err)
	}
	if !strings.Contains(output, "warning: layer file missing during delete") || !strings.Contains(output, missingDigest) {
		t.Fatalf("expected missing layer warning in output:\n%s", output)
	}
}

func captureStdoutMain(fn func() error) (string, error) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		return "", err
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()

	runErr := fn()
	_ = w.Close()
	data, readErr := io.ReadAll(r)
	_ = r.Close()
	if readErr != nil {
		return "", readErr
	}
	return string(data), runErr
}
