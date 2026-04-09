package image

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"docksmith/internal/store"
)

func TestComputeCanonicalDigestIsStable(t *testing.T) {
	manifest := Manifest{
		Name:    "demo",
		Tag:     "latest",
		Digest:  "sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		Created: "2026-01-01T00:00:00Z",
		Config: ManifestConfig{
			Env:        []string{"A=1", "B=2"},
			Cmd:        []string{"/bin/sh", "-c", "echo hi"},
			WorkingDir: "/work",
		},
		Layers: []ManifestLayer{
			{Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 12, CreatedBy: "COPY a b"},
			{Digest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Size: 34, CreatedBy: "RUN echo hi"},
		},
	}

	d1, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}

	manifest.Digest = ""
	d2, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}

	if d1 != d2 {
		t.Fatalf("digest should ignore existing digest field; got %q vs %q", d1, d2)
	}

	d3, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}
	if d2 != d3 {
		t.Fatalf("digest should be deterministic; got %q vs %q", d2, d3)
	}
}

func TestComputeCanonicalDigestChangesWhenManifestChanges(t *testing.T) {
	base := Manifest{
		Name:    "demo",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config: ManifestConfig{
			Env:        []string{"A=1"},
			Cmd:        []string{"/bin/echo", "hello"},
			WorkingDir: "/",
		},
		Layers: []ManifestLayer{{Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 1, CreatedBy: "RUN true"}},
	}

	d1, err := ComputeCanonicalDigest(base)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}

	changed := base
	changed.Config.WorkingDir = "/app"
	d2, err := ComputeCanonicalDigest(changed)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}

	if d1 == d2 {
		t.Fatalf("digest should change when manifest content changes")
	}
}

func TestWriteManifestComputesDigestAndWritesAtomically(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	manifest := Manifest{
		Name:    "library/alpine",
		Tag:     "latest",
		Created: "2026-01-01T00:00:00Z",
		Config: ManifestConfig{
			Env:        []string{"PATH=/usr/bin"},
			Cmd:        []string{"/bin/sh"},
			WorkingDir: "/",
		},
		Layers: []ManifestLayer{{Digest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 10, CreatedBy: "FROM seed"}},
	}

	written, path, err := WriteManifest(paths, manifest)
	if err != nil {
		t.Fatalf("WriteManifest() error = %v", err)
	}
	if !strings.HasPrefix(written.Digest, "sha256:") {
		t.Fatalf("WriteManifest() digest = %q, expected sha256: prefix", written.Digest)
	}

	decoded, err := ReadManifest(path)
	if err != nil {
		t.Fatalf("ReadManifest() error = %v", err)
	}
	if decoded.Digest != written.Digest {
		t.Fatalf("written digest %q differs from decoded digest %q", written.Digest, decoded.Digest)
	}

	recomputed, err := ComputeCanonicalDigest(decoded)
	if err != nil {
		t.Fatalf("ComputeCanonicalDigest() error = %v", err)
	}
	if recomputed != decoded.Digest {
		t.Fatalf("recomputed digest %q differs from decoded digest %q", recomputed, decoded.Digest)
	}

	// Assert JSON field naming for spec compatibility.
	data, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	jsonText := string(data)
	for _, key := range []string{"\"name\"", "\"tag\"", "\"digest\"", "\"created\"", "\"config\"", "\"layers\"", "\"Env\"", "\"Cmd\"", "\"WorkingDir\"", "\"createdBy\""} {
		if !strings.Contains(jsonText, key) {
			t.Fatalf("manifest json missing key %s: %s", key, jsonText)
		}
	}
}

func TestResolveCreatedPreservesOriginalOnFullCacheHit(t *testing.T) {
	existing := &Manifest{Created: "2026-02-02T10:00:00Z"}
	now := time.Date(2026, 3, 3, 12, 0, 0, 0, time.UTC)

	got := ResolveCreated(existing, true, now)
	if got != existing.Created {
		t.Fatalf("ResolveCreated() = %q, want existing %q", got, existing.Created)
	}
}

func TestResolveCreatedUsesNowWhenNotPreserving(t *testing.T) {
	now := time.Date(2026, 3, 3, 12, 0, 0, 123, time.UTC)
	got := ResolveCreated(nil, false, now)
	want := now.Format(time.RFC3339Nano)
	if got != want {
		t.Fatalf("ResolveCreated() = %q, want %q", got, want)
	}
}
