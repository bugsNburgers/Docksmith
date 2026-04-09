package image

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"docksmith/internal/store"
)

// ImportResult describes one imported image bundle.
type ImportResult struct {
	Ref          string
	ManifestPath string
	LayerDigests []string
}

// ImportBundles imports one or more local bundle directories into ~/.docksmith.
func ImportBundles(bundlePaths []string) ([]ImportResult, error) {
	paths, err := store.OpenDefault()
	if err != nil {
		return nil, err
	}
	return ImportBundlesWithPaths(paths, bundlePaths)
}

// ImportBundlesWithPaths imports local bundles into the provided store paths.
func ImportBundlesWithPaths(paths store.Paths, bundlePaths []string) ([]ImportResult, error) {
	results := make([]ImportResult, 0, len(bundlePaths))
	for _, bundlePath := range bundlePaths {
		result, err := importBundle(paths, bundlePath)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func importBundle(paths store.Paths, bundlePath string) (ImportResult, error) {
	bundleAbs, err := filepath.Abs(bundlePath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("resolve bundle path %q: %w", bundlePath, err)
	}
	info, err := os.Stat(bundleAbs)
	if err != nil {
		return ImportResult{}, fmt.Errorf("stat bundle path %q: %w", bundlePath, err)
	}
	if !info.IsDir() {
		return ImportResult{}, fmt.Errorf("bundle path %q must be a directory", bundlePath)
	}

	manifestPath := filepath.Join(bundleAbs, "manifest.json")
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		return ImportResult{}, err
	}
	if strings.TrimSpace(manifest.Name) == "" || strings.TrimSpace(manifest.Tag) == "" {
		return ImportResult{}, fmt.Errorf("bundle %q manifest must include name and tag", bundlePath)
	}

	recomputed, err := ComputeCanonicalDigest(manifest)
	if err != nil {
		return ImportResult{}, err
	}
	if manifest.Digest != "" && manifest.Digest != recomputed {
		return ImportResult{}, fmt.Errorf("bundle %q manifest digest mismatch: got %q, expected %q", bundlePath, manifest.Digest, recomputed)
	}
	manifest.Digest = recomputed

	for _, layerMeta := range manifest.Layers {
		sourceLayer := filepath.Join(bundleAbs, "layers", layerMeta.Digest)
		layerBytes, err := os.ReadFile(sourceLayer)
		if err != nil {
			return ImportResult{}, fmt.Errorf("read layer %q from bundle %q: %w", layerMeta.Digest, bundlePath, err)
		}
		targetLayer, err := store.LayerTarPath(paths, layerMeta.Digest)
		if err != nil {
			return ImportResult{}, err
		}
		if err := store.WriteFileAtomic(targetLayer, layerBytes, 0o644); err != nil {
			return ImportResult{}, err
		}
	}

	written, writtenPath, err := WriteManifest(paths, manifest)
	if err != nil {
		return ImportResult{}, err
	}
	result := ImportResult{
		Ref:          written.Name + ":" + written.Tag,
		ManifestPath: writtenPath,
		LayerDigests: make([]string, 0, len(written.Layers)),
	}
	for _, l := range written.Layers {
		result.LayerDigests = append(result.LayerDigests, l.Digest)
	}
	return result, nil
}
