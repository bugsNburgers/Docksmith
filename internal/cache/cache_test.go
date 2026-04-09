package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docksmith/internal/store"
)

func TestComputeKeyStableForSameInputs(t *testing.T) {
	in := KeyInput{
		PreviousLayerDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		RawInstruction:      "COPY app/**/*.txt /dst",
		WorkDir:             "/app",
		Env:                 []string{"B=2", "A=1"},
		CopyContentHash:     "abc123",
	}
	k1 := ComputeKey(in)
	k2 := ComputeKey(in)
	if k1 != k2 {
		t.Fatalf("ComputeKey() unstable: %q != %q", k1, k2)
	}
}

func TestComputeKeyInvalidationTriggers(t *testing.T) {
	base := KeyInput{
		PreviousLayerDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		RawInstruction:      "RUN echo hello",
		WorkDir:             "/",
		Env:                 []string{"A=1", "B=2"},
		CopyContentHash:     "",
	}
	baseKey := ComputeKey(base)

	variants := []KeyInput{
		{PreviousLayerDigest: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", RawInstruction: base.RawInstruction, WorkDir: base.WorkDir, Env: base.Env, CopyContentHash: base.CopyContentHash},
		{PreviousLayerDigest: base.PreviousLayerDigest, RawInstruction: "RUN echo bye", WorkDir: base.WorkDir, Env: base.Env, CopyContentHash: base.CopyContentHash},
		{PreviousLayerDigest: base.PreviousLayerDigest, RawInstruction: base.RawInstruction, WorkDir: "/app", Env: base.Env, CopyContentHash: base.CopyContentHash},
		{PreviousLayerDigest: base.PreviousLayerDigest, RawInstruction: base.RawInstruction, WorkDir: base.WorkDir, Env: []string{"A=1", "B=3"}, CopyContentHash: base.CopyContentHash},
		{PreviousLayerDigest: base.PreviousLayerDigest, RawInstruction: "COPY a b", WorkDir: base.WorkDir, Env: base.Env, CopyContentHash: "different"},
	}

	for i, in := range variants {
		if got := ComputeKey(in); got == baseKey {
			t.Fatalf("variant %d should invalidate key", i)
		}
	}
}

func TestComputeKeyEnvOrderIndependent(t *testing.T) {
	a := KeyInput{PreviousLayerDigest: "p", RawInstruction: "RUN true", WorkDir: "/", Env: []string{"B=2", "A=1"}}
	b := KeyInput{PreviousLayerDigest: "p", RawInstruction: "RUN true", WorkDir: "/", Env: []string{"A=1", "B=2"}}
	if ComputeKey(a) != ComputeKey(b) {
		t.Fatal("ComputeKey() should normalize env ordering")
	}
}

func TestIndexSaveLoadRoundTrip(t *testing.T) {
	paths := store.ResolvePaths(t.TempDir())
	if err := store.EnsureLayout(paths); err != nil {
		t.Fatalf("EnsureLayout() error = %v", err)
	}

	idx := &Index{Entries: map[string]Entry{
		"k1": {LayerDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", LayerSize: 12, CreatedBy: "COPY a b"},
	}}
	if err := idx.Save(paths); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, err := LoadIndex(paths)
	if err != nil {
		t.Fatalf("LoadIndex() error = %v", err)
	}
	entry, ok := loaded.Lookup("k1")
	if !ok {
		t.Fatal("expected key k1 in loaded index")
	}
	if !strings.HasPrefix(entry.LayerDigest, "sha256:") || entry.LayerSize != 12 || entry.CreatedBy != "COPY a b" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	if _, err := os.Stat(filepath.Join(paths.Cache, "index.json")); err != nil {
		t.Fatalf("expected index file to exist: %v", err)
	}
}
