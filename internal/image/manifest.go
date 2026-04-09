package image

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"docksmith/internal/store"
)

// Manifest is the image metadata record stored under ~/.docksmith/images.
type Manifest struct {
	Name    string            `json:"name"`
	Tag     string            `json:"tag"`
	Digest  string            `json:"digest"`
	Created string            `json:"created"`
	Config  ManifestConfig    `json:"config"`
	Layers  []ManifestLayer   `json:"layers"`
}

// ManifestConfig stores image runtime configuration.
type ManifestConfig struct {
	Env        []string `json:"Env"`
	Cmd        []string `json:"Cmd"`
	WorkingDir string   `json:"WorkingDir"`
}

// ManifestLayer describes one layer in order.
type ManifestLayer struct {
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	CreatedBy string `json:"createdBy"`
}

// ComputeCanonicalDigest computes sha256 over deterministic JSON with digest blanked.
func ComputeCanonicalDigest(manifest Manifest) (string, error) {
	payload, err := canonicalBytesWithBlankDigest(manifest)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ResolveCreated returns the timestamp to use for a new manifest write.
// If fullCacheHit is true and an existing manifest is provided, the original
// created timestamp is preserved to keep the digest stable.
func ResolveCreated(existing *Manifest, fullCacheHit bool, now time.Time) string {
	if fullCacheHit && existing != nil && existing.Created != "" {
		return existing.Created
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return now.UTC().Format(time.RFC3339Nano)
}

// WriteManifest computes canonical digest and atomically writes the manifest.
func WriteManifest(paths store.Paths, manifest Manifest) (Manifest, string, error) {
	if manifest.Name == "" || manifest.Tag == "" {
		return Manifest{}, "", fmt.Errorf("manifest requires name and tag")
	}
	if manifest.Created == "" {
		manifest.Created = ResolveCreated(nil, false, time.Now().UTC())
	}

	digest, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		return Manifest{}, "", err
	}
	manifest.Digest = digest

	path, err := store.ImageManifestPath(paths, manifest.Name, manifest.Tag)
	if err != nil {
		return Manifest{}, "", err
	}

	data, err := json.Marshal(manifest)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("marshal manifest: %w", err)
	}
	if err := store.WriteFileAtomic(path, data, 0o644); err != nil {
		return Manifest{}, "", err
	}
	return manifest, path, nil
}

// ReadManifest reads and decodes a manifest JSON file.
func ReadManifest(path string) (Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Manifest{}, fmt.Errorf("read manifest %q: %w", path, err)
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode manifest %q: %w", path, err)
	}
	return manifest, nil
}

func canonicalBytesWithBlankDigest(manifest Manifest) ([]byte, error) {
	clone := manifest
	clone.Digest = ""
	data, err := json.Marshal(clone)
	if err != nil {
		return nil, fmt.Errorf("marshal manifest for digest: %w", err)
	}
	return data, nil
}
