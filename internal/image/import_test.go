package image

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/store"
)

func TestImportBundlesWithPathsSuccess(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	bundleDir := t.TempDir()
	layerDigest := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mustWriteImportFile(t, filepath.Join(bundleDir, "layers", layerDigest), []byte("layer-bytes"))

	manifest := Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config:  ManifestConfig{WorkingDir: "/", Cmd: []string{"/bin/sh"}},
		Layers:  []ManifestLayer{{Digest: layerDigest, Size: int64(len("layer-bytes")), CreatedBy: "seed"}},
	}
	digest, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}
	manifest.Digest = digest
	mustWriteManifestJSON(t, filepath.Join(bundleDir, "manifest.json"), manifest)

	results, err := ImportBundlesWithPaths(paths, []string{bundleDir})
	if err != nil {
		t.Fatalf("ImportBundlesWithPaths() error = %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("results count = %d, want 1", len(results))
	}
	if results[0].Ref != "base:latest" {
		t.Fatalf("result ref = %q, want %q", results[0].Ref, "base:latest")
	}

	manifestPath, err := store.ImageManifestPath(paths, "base", "latest")
	if err != nil {
		t.Fatalf("ImageManifestPath() error = %v", err)
	}
	if _, err := os.Stat(manifestPath); err != nil {
		t.Fatalf("expected imported manifest to exist: %v", err)
	}
	layerPath, err := store.LayerTarPath(paths, layerDigest)
	if err != nil {
		t.Fatalf("LayerTarPath() error = %v", err)
	}
	if _, err := os.Stat(layerPath); err != nil {
		t.Fatalf("expected imported layer to exist: %v", err)
	}
}

func TestImportBundlesWithPathsDigestMismatch(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	bundleDir := t.TempDir()
	layerDigest := "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	mustWriteImportFile(t, filepath.Join(bundleDir, "layers", layerDigest), []byte("layer"))
	mustWriteImportFile(t, filepath.Join(bundleDir, "manifest.json"), []byte(`{"name":"base","tag":"latest","digest":"sha256:deadbeef","created":"2026-01-01T00:00:00Z","config":{"Env":[],"Cmd":[],"WorkingDir":"/"},"layers":[{"digest":"`+layerDigest+`","size":5,"createdBy":"seed"}]}`))

	_, err := ImportBundlesWithPaths(paths, []string{bundleDir})
	if err == nil {
		t.Fatal("ImportBundlesWithPaths() expected digest mismatch error")
	}
	if !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func mustWriteManifestJSON(t *testing.T, path string, manifest Manifest) {
	t.Helper()
	enc, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	mustWriteImportFile(t, path, enc)
}

func mustWriteImportFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}
