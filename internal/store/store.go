package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	nameSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9]+([._-][A-Za-z0-9]+)*$`)
	tagPattern         = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	digestPattern      = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

// Paths contains the resolved store root and key subdirectories.
type Paths struct {
	Root   string
	Images string
	Layers string
	Cache  string
}

// OpenDefault resolves and auto-creates the default ~/.docksmith layout.
func OpenDefault() (Paths, error) {
	paths, err := ResolveDefaultPaths()
	if err != nil {
		return Paths{}, err
	}
	if err := EnsureLayout(paths); err != nil {
		return Paths{}, err
	}
	return paths, nil
}

// Open resolves and auto-creates a store layout for the provided root.
func Open(root string) (Paths, error) {
	paths := ResolvePaths(root)
	if err := EnsureLayout(paths); err != nil {
		return Paths{}, err
	}
	return paths, nil
}

// ResolveDefaultPaths returns resolved store paths under ~/.docksmith.
func ResolveDefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return ResolvePaths(filepath.Join(home, ".docksmith")), nil
}

// ResolvePaths returns store paths for the provided root.
func ResolvePaths(root string) Paths {
	cleanRoot := filepath.Clean(root)
	return Paths{
		Root:   cleanRoot,
		Images: filepath.Join(cleanRoot, "images"),
		Layers: filepath.Join(cleanRoot, "layers"),
		Cache:  filepath.Join(cleanRoot, "cache"),
	}
}

// EnsureLayout creates ~/.docksmith and key subdirectories if they are missing.
func EnsureLayout(paths Paths) error {
	for _, dir := range []string{paths.Root, paths.Images, paths.Layers, paths.Cache} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create store directory %q: %w", dir, err)
		}
	}
	return nil
}

// ParseImageRef parses an image reference in name:tag form.
func ParseImageRef(ref string) (string, string, error) {
	if strings.TrimSpace(ref) == "" {
		return "", "", errors.New("image reference is empty, expected name:tag")
	}
	if strings.Count(ref, ":") != 1 {
		return "", "", fmt.Errorf("invalid image reference %q: expected name:tag", ref)
	}

	parts := strings.SplitN(ref, ":", 2)
	name := strings.TrimSpace(parts[0])
	tag := strings.TrimSpace(parts[1])

	if name == "" {
		return "", "", fmt.Errorf("invalid image reference %q: name is empty", ref)
	}
	if tag == "" {
		return "", "", fmt.Errorf("invalid image reference %q: tag is empty", ref)
	}

	for _, segment := range strings.Split(name, "/") {
		if segment == "" {
			return "", "", fmt.Errorf("invalid image reference %q: name contains empty path segment", ref)
		}
		if !nameSegmentPattern.MatchString(segment) {
			return "", "", fmt.Errorf("invalid image reference %q: invalid name segment %q", ref, segment)
		}
	}

	if !tagPattern.MatchString(tag) {
		return "", "", fmt.Errorf("invalid image reference %q: invalid tag %q", ref, tag)
	}

	return name, tag, nil
}

// ImageManifestPath returns the path to a manifest JSON file for name:tag.
func ImageManifestPath(paths Paths, name, tag string) (string, error) {
	if _, _, err := ParseImageRef(name + ":" + tag); err != nil {
		return "", err
	}
	return filepath.Join(paths.Images, filepath.FromSlash(name), tag+".json"), nil
}

// ImageManifestPathFromRef returns the path to a manifest JSON file for a name:tag reference.
func ImageManifestPathFromRef(paths Paths, ref string) (string, error) {
	name, tag, err := ParseImageRef(ref)
	if err != nil {
		return "", err
	}
	return ImageManifestPath(paths, name, tag)
}

// LayerTarPath returns the canonical layer tar path for a digest.
func LayerTarPath(paths Paths, digest string) (string, error) {
	if !digestPattern.MatchString(digest) {
		return "", fmt.Errorf("invalid layer digest %q: expected sha256:<64 lowercase hex>", digest)
	}
	return filepath.Join(paths.Layers, digest), nil
}

// WriteFileAtomic writes a file through a temporary path and atomically renames it.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create parent directory %q: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".docksmith-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %q: %w", tmpPath, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file %q: %w", tmpPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %q: %w", tmpPath, err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("atomic rename %q -> %q: %w", tmpPath, path, err)
	}
	cleanup = false
	return nil
}
