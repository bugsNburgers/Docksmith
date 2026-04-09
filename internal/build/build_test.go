package build

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"docksmith/internal/image"
	"docksmith/internal/layer"
	"docksmith/internal/store"
)

func TestRunWithPathsBuildsFromLocalBaseAndAppendsLayers(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	baseRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(baseRoot, "base.txt"), []byte("base"), 0o644)
	baseTar, err := layer.CreateDeltaTar(baseRoot, []string{"base.txt"})
	if err != nil {
		t.Fatalf("CreateDeltaTar() error = %v", err)
	}
	baseDigest, _, err := layer.StoreLayerTar(paths, baseTar)
	if err != nil {
		t.Fatalf("StoreLayerTar() error = %v", err)
	}

	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config: image.ManifestConfig{
			Env:        []string{"BASE_ENV=1"},
			Cmd:        []string{"/bin/echo", "base"},
			WorkingDir: "/",
		},
		Layers: []image.ManifestLayer{{Digest: baseDigest, Size: int64(len(baseTar)), CreatedBy: "seed"}},
	})
	if err != nil {
		t.Fatalf("WriteManifest(base) error = %v", err)
	}

	contextDir := t.TempDir()
	docksmithfile := strings.Join([]string{
		"FROM base",
		"WORKDIR /app",
		"ENV APP_ENV=prod",
		"CMD [\"/bin/echo\",\"hello\"]",
		"COPY app.txt app.txt",
	}, "\n")
	mustWriteFile(t, filepath.Join(contextDir, "Docksmithfile"), []byte(docksmithfile), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "app.txt"), []byte("hello"), 0o644)

	err = runWithPaths(Options{Tag: "demo:latest", ContextPath: contextDir}, paths, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatalf("runWithPaths() error = %v", err)
	}

	manifestPath, err := store.ImageManifestPath(paths, "demo", "latest")
	if err != nil {
		t.Fatalf("ImageManifestPath() error = %v", err)
	}
	built, err := image.ReadManifest(manifestPath)
	if err != nil {
		t.Fatalf("ReadManifest() error = %v", err)
	}

	if built.Name != "demo" || built.Tag != "latest" {
		t.Fatalf("unexpected built image ref: %s:%s", built.Name, built.Tag)
	}
	if built.Config.WorkingDir != "/app" {
		t.Fatalf("WorkingDir = %q, want %q", built.Config.WorkingDir, "/app")
	}
	if len(built.Config.Cmd) != 2 || built.Config.Cmd[0] != "/bin/echo" || built.Config.Cmd[1] != "hello" {
		t.Fatalf("unexpected Cmd: %+v", built.Config.Cmd)
	}
	if !containsString(built.Config.Env, "APP_ENV=prod") {
		t.Fatalf("expected APP_ENV=prod in env, got %+v", built.Config.Env)
	}
	if len(built.Layers) != 2 {
		t.Fatalf("layers count = %d, want 2 (base + copy)", len(built.Layers))
	}
}

func TestRunWithPathsFailsWhenFromImageMissing(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	contextDir := t.TempDir()
	mustWriteFile(t, filepath.Join(contextDir, "Docksmithfile"), []byte("FROM missing:latest\n"), 0o644)

	err := runWithPaths(Options{Tag: "demo:latest", ContextPath: contextDir}, paths, time.Now().UTC())
	if err == nil {
		t.Fatal("runWithPaths() expected missing base image error")
	}
	if !strings.Contains(err.Error(), "not found in local store") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunWithPathsPreservesCreatedOnFullCacheHit(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	baseRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(baseRoot, "seed.txt"), []byte("seed"), 0o644)
	baseTar, err := layer.CreateDeltaTar(baseRoot, []string{"seed.txt"})
	if err != nil {
		t.Fatalf("CreateDeltaTar() error = %v", err)
	}
	baseDigest, _, err := layer.StoreLayerTar(paths, baseTar)
	if err != nil {
		t.Fatalf("StoreLayerTar() error = %v", err)
	}
	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
		Layers:  []image.ManifestLayer{{Digest: baseDigest, Size: int64(len(baseTar)), CreatedBy: "seed"}},
	})
	if err != nil {
		t.Fatalf("WriteManifest(base) error = %v", err)
	}

	contextDir := t.TempDir()
	mustWriteFile(t, filepath.Join(contextDir, "Docksmithfile"), []byte("FROM base\nCOPY app.txt /app/app.txt\n"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "app.txt"), []byte("hello"), 0o644)

	firstNow := time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC)
	if err := runWithPaths(Options{Tag: "demo:latest", ContextPath: contextDir}, paths, firstNow); err != nil {
		t.Fatalf("first runWithPaths() error = %v", err)
	}
	manifestPath, err := store.ImageManifestPath(paths, "demo", "latest")
	if err != nil {
		t.Fatalf("ImageManifestPath() error = %v", err)
	}
	firstManifest, err := image.ReadManifest(manifestPath)
	if err != nil {
		t.Fatalf("ReadManifest(first) error = %v", err)
	}

	secondNow := time.Date(2026, 6, 7, 8, 9, 10, 0, time.UTC)
	if err := runWithPaths(Options{Tag: "demo:latest", ContextPath: contextDir}, paths, secondNow); err != nil {
		t.Fatalf("second runWithPaths() error = %v", err)
	}
	secondManifest, err := image.ReadManifest(manifestPath)
	if err != nil {
		t.Fatalf("ReadManifest(second) error = %v", err)
	}

	if firstManifest.Created != secondManifest.Created {
		t.Fatalf("created should be preserved on full cache hit: %q != %q", firstManifest.Created, secondManifest.Created)
	}
	if firstManifest.Digest != secondManifest.Digest {
		t.Fatalf("digest should remain identical on full cache hit: %q != %q", firstManifest.Digest, secondManifest.Digest)
	}
}

func TestRunWithPathsCacheCascadeAfterFirstMiss(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	baseRoot := t.TempDir()
	mustWriteFile(t, filepath.Join(baseRoot, "seed.txt"), []byte("seed"), 0o644)
	baseTar, err := layer.CreateDeltaTar(baseRoot, []string{"seed.txt"})
	if err != nil {
		t.Fatalf("CreateDeltaTar() error = %v", err)
	}
	baseDigest, _, err := layer.StoreLayerTar(paths, baseTar)
	if err != nil {
		t.Fatalf("StoreLayerTar() error = %v", err)
	}
	_, _, err = image.WriteManifest(paths, image.Manifest{
		Name:    "base",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config:  image.ManifestConfig{WorkingDir: "/"},
		Layers:  []image.ManifestLayer{{Digest: baseDigest, Size: int64(len(baseTar)), CreatedBy: "seed"}},
	})
	if err != nil {
		t.Fatalf("WriteManifest(base) error = %v", err)
	}

	contextDir := t.TempDir()
	mustWriteFile(t, filepath.Join(contextDir, "Docksmithfile"), []byte("FROM base\nCOPY first.txt /workspace/first.txt\nCOPY second.txt /workspace/second.txt\n"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "first.txt"), []byte("v1"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "second.txt"), []byte("stable"), 0o644)

	firstOut := &bytes.Buffer{}
	if err := runWithPathsAndOutput(Options{Tag: "cascade:latest", ContextPath: contextDir}, paths, time.Now().UTC(), firstOut); err != nil {
		t.Fatalf("first runWithPathsAndOutput() error = %v", err)
	}
	if strings.Count(firstOut.String(), "[CACHE MISS]") < 2 {
		t.Fatalf("first run should miss both COPY steps, output:\n%s", firstOut.String())
	}

	// Change first COPY input only. Without cascade, second COPY could hit old cache.
	mustWriteFile(t, filepath.Join(contextDir, "first.txt"), []byte("v2"), 0o644)

	secondOut := &bytes.Buffer{}
	if err := runWithPathsAndOutput(Options{Tag: "cascade:latest", ContextPath: contextDir}, paths, time.Now().UTC(), secondOut); err != nil {
		t.Fatalf("second runWithPathsAndOutput() error = %v", err)
	}
	out := secondOut.String()
	if strings.Contains(out, "COPY second.txt /workspace/second.txt [CACHE HIT]") {
		t.Fatalf("second COPY should be CACHE MISS due to cascade, output:\n%s", out)
	}
	if !strings.Contains(out, "COPY second.txt /workspace/second.txt [CACHE MISS]") {
		t.Fatalf("missing CACHE MISS marker for second COPY, output:\n%s", out)
	}
}

func TestApplyCopyInstructionGlobSupportAndDeterministicOrdering(t *testing.T) {
	contextDir := t.TempDir()
	workingRoot := t.TempDir()

	mustWriteFile(t, filepath.Join(contextDir, "app", "a.txt"), []byte("a"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "app", "nested", "b.txt"), []byte("b"), 0o644)
	mustWriteFile(t, filepath.Join(contextDir, "app", "nested", "skip.log"), []byte("x"), 0o644)

	changed, err := applyCopyInstruction(contextDir, workingRoot, "/", "app/**/*.txt", "/dst")
	if err != nil {
		t.Fatalf("applyCopyInstruction() error = %v", err)
	}

	if !sort.StringsAreSorted(changed) {
		t.Fatalf("changed paths must be deterministic sorted order, got %+v", changed)
	}

	wantChanged := []string{"dst/app/a.txt", "dst/app/nested/b.txt"}
	if !reflect.DeepEqual(changed, wantChanged) {
		t.Fatalf("changed paths = %+v, want %+v", changed, wantChanged)
	}

	assertFileContent(t, filepath.Join(workingRoot, "dst", "app", "a.txt"), "a")
	assertFileContent(t, filepath.Join(workingRoot, "dst", "app", "nested", "b.txt"), "b")
	if _, err := os.Stat(filepath.Join(workingRoot, "dst", "app", "nested", "skip.log")); err == nil {
		t.Fatal("expected non-matching file to not be copied")
	}
}

func TestApplyCopyInstructionGlobNoMatches(t *testing.T) {
	contextDir := t.TempDir()
	workingRoot := t.TempDir()

	mustWriteFile(t, filepath.Join(contextDir, "one.txt"), []byte("1"), 0o644)

	_, err := applyCopyInstruction(contextDir, workingRoot, "/", "missing/**/*.txt", "/dst")
	if err == nil {
		t.Fatal("applyCopyInstruction() expected no-match error")
	}
	if !strings.Contains(err.Error(), "matched no files") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestApplyCopyInstructionRejectsContextEscapePattern(t *testing.T) {
	contextDir := t.TempDir()
	workingRoot := t.TempDir()

	_, err := applyCopyInstruction(contextDir, workingRoot, "/", "../secret/*.txt", "/dst")
	if err == nil {
		t.Fatal("applyCopyInstruction() expected context escape error")
	}
	if !strings.Contains(err.Error(), "escapes build context") {
		t.Fatalf("unexpected error: %v", err)
	}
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

func containsString(values []string, needle string) bool {
	for _, v := range values {
		if v == needle {
			return true
		}
	}
	return false
}

func assertFileContent(t *testing.T, path string, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error = %v", path, err)
	}
	if string(data) != want {
		t.Fatalf("content of %q = %q, want %q", path, string(data), want)
	}
}
