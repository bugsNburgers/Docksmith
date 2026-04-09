package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/image"
	"docksmith/internal/store"
)

func TestRunImportAndValidateWithImages(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	bundleDir := t.TempDir()
	layerDigest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mustWriteImportTestFile(t, filepath.Join(bundleDir, "layers", layerDigest), []byte("layer"))

	manifest := image.Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
		Layers:  []image.ManifestLayer{{Digest: layerDigest, Size: 5, CreatedBy: "seed"}},
	}
	digest, err := image.ComputeCanonicalDigest(manifest)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}
	manifest.Digest = digest
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	mustWriteImportTestFile(t, filepath.Join(bundleDir, "manifest.json"), manifestJSON)

	importOut, err := captureStdoutImport(func() error { return runImport([]string{bundleDir}) })
	if err != nil {
		t.Fatalf("runImport() error = %v", err)
	}
	if !strings.Contains(importOut, "imported base:latest") {
		t.Fatalf("unexpected import output:\n%s", importOut)
	}

	imagesOut, err := captureStdoutImport(func() error { return runImages(nil) })
	if err != nil {
		t.Fatalf("runImages() error = %v", err)
	}
	if !strings.Contains(imagesOut, "base") || !strings.Contains(imagesOut, "latest") {
		t.Fatalf("expected imported image in images output:\n%s", imagesOut)
	}

	paths, err := store.OpenDefault()
	if err != nil {
		t.Fatalf("store.OpenDefault() error = %v", err)
	}
	manifestPath, err := store.ImageManifestPath(paths, "base", "latest")
	if err != nil {
		t.Fatalf("ImageManifestPath() error = %v", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected manifest at %q: %v", manifestPath, err)
	}
}

func mustWriteImportTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func captureStdoutImport(fn func() error) (string, error) {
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
