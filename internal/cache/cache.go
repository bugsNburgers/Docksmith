package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"docksmith/internal/store"
)

const indexFileName = "index.json"

// Entry stores cache metadata for one COPY or RUN instruction key.
type Entry struct {
	LayerDigest string `json:"layerDigest"`
	LayerSize   int64  `json:"layerSize"`
	CreatedBy   string `json:"createdBy"`
}

// Index stores key->entry mappings persisted in ~/.docksmith/cache/index.json.
type Index struct {
	Entries map[string]Entry `json:"entries"`
}

// KeyInput represents canonical inputs for deterministic cache key generation.
type KeyInput struct {
	PreviousLayerDigest string
	RawInstruction      string
	WorkDir             string
	Env                 []string
	CopyContentHash     string
}

// ComputeKey deterministically hashes the cache key inputs for COPY and RUN steps.
func ComputeKey(in KeyInput) string {
	envSorted := append([]string(nil), in.Env...)
	sort.Strings(envSorted)
	payload := strings.Join([]string{
		"prev=" + in.PreviousLayerDigest,
		"raw=" + in.RawInstruction,
		"workdir=" + in.WorkDir,
		"env=" + strings.Join(envSorted, "\n"),
		"copy=" + in.CopyContentHash,
	}, "\n---\n")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// LoadIndex loads the cache index from disk. Missing files return an empty index.
func LoadIndex(paths store.Paths) (*Index, error) {
	idx := &Index{Entries: map[string]Entry{}}
	data, err := os.ReadFile(filepath.Join(paths.Cache, indexFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return idx, nil
		}
		return nil, fmt.Errorf("read cache index: %w", err)
	}
	if len(data) == 0 {
		return idx, nil
	}
	if err := json.Unmarshal(data, idx); err != nil {
		return nil, fmt.Errorf("decode cache index: %w", err)
	}
	if idx.Entries == nil {
		idx.Entries = map[string]Entry{}
	}
	return idx, nil
}

// Save writes the cache index atomically to disk.
func (i *Index) Save(paths store.Paths) error {
	if i == nil {
		return fmt.Errorf("cache index is nil")
	}
	if i.Entries == nil {
		i.Entries = map[string]Entry{}
	}
	data, err := json.Marshal(i)
	if err != nil {
		return fmt.Errorf("encode cache index: %w", err)
	}
	return store.WriteFileAtomic(filepath.Join(paths.Cache, indexFileName), data, 0o644)
}

// Lookup returns an entry for a key if present.
func (i *Index) Lookup(key string) (Entry, bool) {
	if i == nil || i.Entries == nil {
		return Entry{}, false
	}
	entry, ok := i.Entries[key]
	return entry, ok
}

// Put inserts or replaces the cache entry for key.
func (i *Index) Put(key string, entry Entry) {
	if i.Entries == nil {
		i.Entries = map[string]Entry{}
	}
	i.Entries[key] = entry
}
