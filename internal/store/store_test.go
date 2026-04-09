package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePaths(t *testing.T) {
	tmp := t.TempDir()
	paths := ResolvePaths(filepath.Join(tmp, "custom-root"))

	if paths.Root != filepath.Join(tmp, "custom-root") {
		t.Fatalf("unexpected root path: %q", paths.Root)
	}
	if paths.Images != filepath.Join(tmp, "custom-root", "images") {
		t.Fatalf("unexpected images path: %q", paths.Images)
	}
	if paths.Layers != filepath.Join(tmp, "custom-root", "layers") {
		t.Fatalf("unexpected layers path: %q", paths.Layers)
	}
	if paths.Cache != filepath.Join(tmp, "custom-root", "cache") {
		t.Fatalf("unexpected cache path: %q", paths.Cache)
	}
}

func TestEnsureLayoutCreatesDirectories(t *testing.T) {
	paths := ResolvePaths(filepath.Join(t.TempDir(), ".docksmith"))
	if err := EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	for _, dir := range []string{paths.Root, paths.Images, paths.Layers, paths.Cache} {
		if !isDir(t, dir) {
			t.Fatalf("expected directory to exist: %q", dir)
		}
	}
}

func TestOpenCreatesLayout(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".docksmith")
	paths, err := Open(root)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	for _, dir := range []string{paths.Root, paths.Images, paths.Layers, paths.Cache} {
		if !isDir(t, dir) {
			t.Fatalf("expected directory to exist: %q", dir)
		}
	}
}

func TestParseImageRefValid(t *testing.T) {
	tests := []struct {
		name    string
		ref     string
		wantN   string
		wantTag string
	}{
		{name: "simple", ref: "alpine:latest", wantN: "alpine", wantTag: "latest"},
		{name: "nested-name", ref: "org/base.image:1.2.3", wantN: "org/base.image", wantTag: "1.2.3"},
		{name: "underscore-tag", ref: "demo:build_1", wantN: "demo", wantTag: "build_1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotName, gotTag, err := ParseImageRef(tt.ref)
			if err != nil {
				t.Fatalf("ParseImageRef() error = %v", err)
			}
			if gotName != tt.wantN || gotTag != tt.wantTag {
				t.Fatalf("ParseImageRef() = (%q, %q), want (%q, %q)", gotName, gotTag, tt.wantN, tt.wantTag)
			}
		})
	}
}

func TestParseImageRefInvalid(t *testing.T) {
	invalidRefs := []string{
		"",
		"no-tag",
		":latest",
		"demo:",
		"bad/name/:latest",
		"bad*name:latest",
		"demo:bad tag",
		"demo:tag:extra",
	}

	for _, ref := range invalidRefs {
		t.Run(ref, func(t *testing.T) {
			if _, _, err := ParseImageRef(ref); err == nil {
				t.Fatalf("ParseImageRef(%q) expected error, got nil", ref)
			}
		})
	}
}

func TestImageManifestPath(t *testing.T) {
	paths := ResolvePaths("/tmp/.docksmith")
	got, err := ImageManifestPath(paths, "library/alpine", "latest")
	if err != nil {
		t.Fatalf("ImageManifestPath() error = %v", err)
	}
	want := filepath.Join(paths.Images, "library", "alpine", "latest.json")
	if got != want {
		t.Fatalf("ImageManifestPath() = %q, want %q", got, want)
	}
}

func TestImageManifestPathFromRefInvalid(t *testing.T) {
	paths := ResolvePaths("/tmp/.docksmith")
	if _, err := ImageManifestPathFromRef(paths, "invalid-ref"); err == nil {
		t.Fatal("ImageManifestPathFromRef() expected error, got nil")
	}
}

func TestLayerTarPath(t *testing.T) {
	paths := ResolvePaths("/tmp/.docksmith")
	digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	got, err := LayerTarPath(paths, digest)
	if err != nil {
		t.Fatalf("LayerTarPath() error = %v", err)
	}
	want := filepath.Join(paths.Layers, digest)
	if got != want {
		t.Fatalf("LayerTarPath() = %q, want %q", got, want)
	}
}

func TestLayerTarPathInvalidDigest(t *testing.T) {
	paths := ResolvePaths("/tmp/.docksmith")
	if _, err := LayerTarPath(paths, "sha256:nothex"); err == nil {
		t.Fatal("LayerTarPath() expected error, got nil")
	}
}

func isDir(t *testing.T, path string) bool {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return info.IsDir()
}
