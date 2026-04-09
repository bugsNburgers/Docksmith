package image

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/store"
)

func TestListWithPathsReturnsSortedImages(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	mustWriteManifest(t, paths, Manifest{Name: "zeta", Tag: "v1", Created: "2026-01-03T00:00:00Z", Digest: "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"})
	mustWriteManifest(t, paths, Manifest{Name: "alpha", Tag: "v2", Created: "2026-01-02T00:00:00Z", Digest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"})
	mustWriteManifest(t, paths, Manifest{Name: "alpha", Tag: "v1", Created: "2026-01-01T00:00:00Z", Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})

	images, err := ListWithPaths(paths)
	if err != nil {
		t.Fatalf("ListWithPaths() error = %v", err)
	}
	if len(images) != 3 {
		t.Fatalf("ListWithPaths() count = %d, want 3", len(images))
	}

	got := []string{images[0].Name + ":" + images[0].Tag, images[1].Name + ":" + images[1].Tag, images[2].Name + ":" + images[2].Tag}
	want := []string{"alpha:v1", "alpha:v2", "zeta:v1"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("sorted refs = %v, want %v", got, want)
	}

	wantID := strings.TrimPrefix(images[0].Digest, "sha256:")
	if len(wantID) > 12 {
		wantID = wantID[:12]
	}
	if images[0].ID12() != wantID {
		t.Fatalf("ID12() = %q, want %q", images[0].ID12(), wantID)
	}
}

func TestRemoveWithPathsDeletesManifestAndLayers(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	digest1 := "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	digest2 := "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	writeLayerFile(t, paths, digest1)
	writeLayerFile(t, paths, digest2)

	mustWriteManifest(t, paths, Manifest{
		Name:    "demo",
		Tag:     "latest",
		Digest:  "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Created: "2026-01-01T00:00:00Z",
		Layers: []ManifestLayer{
			{Digest: digest1, Size: 1, CreatedBy: "COPY a b"},
			{Digest: digest2, Size: 1, CreatedBy: "RUN true"},
		},
	})

	result, err := RemoveWithPaths(paths, "demo:latest")
	if err != nil {
		t.Fatalf("RemoveWithPaths() error = %v", err)
	}
	if len(result.RemovedLayers) != 2 {
		t.Fatalf("RemovedLayers count = %d, want 2", len(result.RemovedLayers))
	}
	if len(result.MissingLayerFiles) != 0 {
		t.Fatalf("MissingLayerFiles = %v, want empty", result.MissingLayerFiles)
	}

	manifestPath, _ := store.ImageManifestPath(paths, "demo", "latest")
	if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
		t.Fatalf("manifest should be removed, stat err = %v", err)
	}
}

func TestRemoveWithPathsMissingLayerFileReported(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	digestPresent := "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	digestMissing := "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	writeLayerFile(t, paths, digestPresent)

	mustWriteManifest(t, paths, Manifest{
		Name:    "demo",
		Tag:     "latest",
		Digest:  "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		Created: "2026-01-01T00:00:00Z",
		Layers: []ManifestLayer{
			{Digest: digestPresent, Size: 1, CreatedBy: "COPY a b"},
			{Digest: digestMissing, Size: 1, CreatedBy: "RUN true"},
		},
	})

	result, err := RemoveWithPaths(paths, "demo:latest")
	if err != nil {
		t.Fatalf("RemoveWithPaths() error = %v", err)
	}
	if len(result.MissingLayerFiles) != 1 || result.MissingLayerFiles[0] != digestMissing {
		t.Fatalf("MissingLayerFiles = %v, want [%s]", result.MissingLayerFiles, digestMissing)
	}
}

func TestRemoveWithPathsNotFound(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	_, err := RemoveWithPaths(paths, "missing:latest")
	if err == nil {
		t.Fatal("RemoveWithPaths() expected not found error")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func mustWriteManifest(t *testing.T, paths store.Paths, manifest Manifest) {
	t.Helper()
	if manifest.Config.WorkingDir == "" {
		manifest.Config.WorkingDir = "/"
	}
	if _, _, err := WriteManifest(paths, manifest); err != nil {
		t.Fatalf("WriteManifest() error = %v", err)
	}
}

func writeLayerFile(t *testing.T, paths store.Paths, digest string) {
	t.Helper()
	layerPath, err := store.LayerTarPath(paths, digest)
	if err != nil {
		t.Fatalf("LayerTarPath() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layerPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(layerPath, []byte("layer"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}
