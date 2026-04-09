package layer

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"docksmith/internal/store"
)

func TestCreateDeltaTarDeterministicAcrossIdenticalInput(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()

	writeFile(t, filepath.Join(rootA, "a.txt"), []byte("alpha"), 0o644)
	writeFile(t, filepath.Join(rootA, "nested", "b.txt"), []byte("beta"), 0o600)
	writeFile(t, filepath.Join(rootB, "a.txt"), []byte("alpha"), 0o644)
	writeFile(t, filepath.Join(rootB, "nested", "b.txt"), []byte("beta"), 0o600)

	_ = os.Chtimes(filepath.Join(rootA, "a.txt"), time.Unix(1000, 0), time.Unix(1000, 0))
	_ = os.Chtimes(filepath.Join(rootB, "a.txt"), time.Unix(2000, 0), time.Unix(2000, 0))

	changed := []string{"nested", "a.txt"}
	tarA, err := CreateDeltaTar(rootA, changed)
	if err != nil {
		t.Fatalf("CreateDeltaTar(rootA) error = %v", err)
	}
	tarB, err := CreateDeltaTar(rootB, changed)
	if err != nil {
		t.Fatalf("CreateDeltaTar(rootB) error = %v", err)
	}

	if !bytes.Equal(tarA, tarB) {
		t.Fatalf("expected deterministic tar bytes for identical content")
	}

	dA := ComputeDigest(tarA)
	dB := ComputeDigest(tarB)
	if dA != dB {
		t.Fatalf("expected deterministic digest, got %q and %q", dA, dB)
	}
}

func TestCreateDeltaTarSortedEntryOrder(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "z.txt"), []byte("z"), 0o644)
	writeFile(t, filepath.Join(root, "a", "x.txt"), []byte("x"), 0o644)
	writeFile(t, filepath.Join(root, "a", "y.txt"), []byte("y"), 0o644)

	tarBytes, err := CreateDeltaTar(root, []string{"z.txt", "a"})
	if err != nil {
		t.Fatalf("CreateDeltaTar() error = %v", err)
	}

	names := tarEntryNames(t, tarBytes)
	if !sort.StringsAreSorted(names) {
		t.Fatalf("tar entry names are not sorted: %+v", names)
	}
}

func TestExtractTarOverwritesExistingFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "data", "value.txt"), []byte("new-value"), 0o644)

	tarBytes, err := CreateDeltaTar(root, []string{"data"})
	if err != nil {
		t.Fatalf("CreateDeltaTar() error = %v", err)
	}

	dest := t.TempDir()
	writeFile(t, filepath.Join(dest, "data", "value.txt"), []byte("old-value"), 0o644)

	if err := ExtractTar(dest, tarBytes); err != nil {
		t.Fatalf("ExtractTar() error = %v", err)
	}

	got, err := os.ReadFile(filepath.Join(dest, "data", "value.txt"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(got) != "new-value" {
		t.Fatalf("file content = %q, want %q", string(got), "new-value")
	}
}

func TestStoreLayerTarWritesAtDigestPath(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	payload := []byte("tar-payload")
	digest, layerPath, err := StoreLayerTar(paths, payload)
	if err != nil {
		t.Fatalf("StoreLayerTar() error = %v", err)
	}

	expectedPath, err := store.LayerTarPath(paths, digest)
	if err != nil {
		t.Fatalf("LayerTarPath() error = %v", err)
	}
	if layerPath != expectedPath {
		t.Fatalf("StoreLayerTar() path = %q, want %q", layerPath, expectedPath)
	}

	stored, err := os.ReadFile(layerPath)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if !reflect.DeepEqual(stored, payload) {
		t.Fatalf("stored payload mismatch")
	}
}

func tarEntryNames(t *testing.T, tarBytes []byte) []string {
	t.Helper()
	tr := tar.NewReader(bytes.NewReader(tarBytes))
	var names []string
	for {
		hdr, err := tr.Next()
		if err != nil {
			if err == io.EOF {
				break
			}
			t.Fatalf("tar.Next() error = %v", err)
		}
		names = append(names, hdr.Name)
	}
	return names
}

func writeFile(t *testing.T, path string, data []byte, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}
