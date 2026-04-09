package image

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"docksmith/internal/store"
)

// Image represents one local image entry.
type Image struct {
	Name    string
	Tag     string
	Digest  string
	Created string
}

// ID12 returns a short digest prefix suitable for tabular display.
func (i Image) ID12() string {
	d := strings.TrimPrefix(i.Digest, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

// RemoveResult captures details from image removal.
type RemoveResult struct {
	Ref               string
	ManifestPath      string
	RemovedLayers     []string
	MissingLayerFiles []string
}

// List enumerates image manifests from the local store.
func List() ([]Image, error) {
	paths, err := store.OpenDefault()
	if err != nil {
		return nil, err
	}
	return ListWithPaths(paths)
}

// ListWithPaths enumerates image manifests from the provided store paths.
func ListWithPaths(paths store.Paths) ([]Image, error) {
	out := make([]Image, 0)
	err := filepath.WalkDir(paths.Images, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}

		manifest, err := ReadManifest(path)
		if err != nil {
			return fmt.Errorf("read image manifest %q: %w", path, err)
		}
		out = append(out, Image{
			Name:    manifest.Name,
			Tag:     manifest.Tag,
			Digest:  manifest.Digest,
			Created: manifest.Created,
		})
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return []Image{}, nil
		}
		return nil, err
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Tag < out[j].Tag
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Remove deletes an image manifest and listed layers.
func Remove(ref string) error {
	_, err := RemoveWithReport(ref)
	return err
}

// RemoveWithReport deletes an image and returns deletion details.
func RemoveWithReport(ref string) (RemoveResult, error) {
	paths, err := store.OpenDefault()
	if err != nil {
		return RemoveResult{}, err
	}
	return RemoveWithPaths(paths, ref)
}

// RemoveWithPaths deletes an image from the provided store paths.
func RemoveWithPaths(paths store.Paths, ref string) (RemoveResult, error) {
	name, tag, err := store.ParseImageRef(ref)
	if err != nil {
		return RemoveResult{}, err
	}

	manifestPath, err := store.ImageManifestPath(paths, name, tag)
	if err != nil {
		return RemoveResult{}, err
	}
	manifest, err := ReadManifest(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RemoveResult{}, fmt.Errorf("image %q not found", ref)
		}
		return RemoveResult{}, err
	}

	result := RemoveResult{Ref: ref, ManifestPath: manifestPath}
	for _, layerMeta := range manifest.Layers {
		layerPath, err := store.LayerTarPath(paths, layerMeta.Digest)
		if err != nil {
			return RemoveResult{}, err
		}
		if err := os.Remove(layerPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				result.MissingLayerFiles = append(result.MissingLayerFiles, layerMeta.Digest)
				continue
			}
			return RemoveResult{}, fmt.Errorf("remove layer %q: %w", layerMeta.Digest, err)
		}
		result.RemovedLayers = append(result.RemovedLayers, layerMeta.Digest)
	}

	if err := os.Remove(manifestPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RemoveResult{}, fmt.Errorf("image %q not found", ref)
		}
		return RemoveResult{}, fmt.Errorf("remove image manifest for %q: %w", ref, err)
	}
	return result, nil
}
