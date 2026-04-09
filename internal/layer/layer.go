package layer

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"docksmith/internal/store"
)

var zeroTime = time.Unix(0, 0).UTC()

// CreateDeltaTar builds a deterministic tar stream from changed paths under root.
func CreateDeltaTar(root string, changedPaths []string) ([]byte, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve root %q: %w", root, err)
	}

	relSet := make(map[string]struct{})
	for _, changed := range changedPaths {
		rel, err := normalizeChangedPath(changed)
		if err != nil {
			return nil, err
		}
		fullPath := filepath.Join(rootAbs, filepath.FromSlash(rel))
		if err := ensureWithinRoot(rootAbs, fullPath); err != nil {
			return nil, fmt.Errorf("path %q escapes root: %w", changed, err)
		}

		info, err := os.Lstat(fullPath)
		if err != nil {
			return nil, fmt.Errorf("stat changed path %q: %w", changed, err)
		}

		if info.IsDir() {
			if err := collectDirEntries(rootAbs, fullPath, relSet); err != nil {
				return nil, err
			}
			continue
		}
		relSet[rel] = struct{}{}
	}

	rels := make([]string, 0, len(relSet))
	for rel := range relSet {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	for _, rel := range rels {
		fullPath := filepath.Join(rootAbs, filepath.FromSlash(rel))
		if err := writeTarEntry(tw, rootAbs, fullPath, rel); err != nil {
			_ = tw.Close()
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close tar writer: %w", err)
	}

	return buf.Bytes(), nil
}

// ExtractTar applies a tar stream into destRoot.
func ExtractTar(destRoot string, tarBytes []byte) error {
	destAbs, err := filepath.Abs(destRoot)
	if err != nil {
		return fmt.Errorf("resolve destination root %q: %w", destRoot, err)
	}
	if err := os.MkdirAll(destAbs, 0o755); err != nil {
		return fmt.Errorf("create destination root %q: %w", destAbs, err)
	}

	tr := tar.NewReader(bytes.NewReader(tarBytes))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}

		rel := filepath.Clean(filepath.FromSlash(hdr.Name))
		if rel == "." {
			if hdr.Typeflag == tar.TypeDir {
				continue
			}
			return fmt.Errorf("tar entry %q is outside destination root", hdr.Name)
		}
		if strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			return fmt.Errorf("tar entry %q is outside destination root", hdr.Name)
		}

		target := filepath.Join(destAbs, rel)
		if err := ensureWithinRoot(destAbs, target); err != nil {
			return fmt.Errorf("tar entry %q escapes destination root: %w", hdr.Name, err)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, fs.FileMode(hdr.Mode)); err != nil {
				return fmt.Errorf("create directory %q: %w", target, err)
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("create parent directory for %q: %w", target, err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fs.FileMode(hdr.Mode))
			if err != nil {
				return fmt.Errorf("open file %q: %w", target, err)
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return fmt.Errorf("write file %q: %w", target, err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("close file %q: %w", target, err)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("create parent directory for symlink %q: %w", target, err)
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return fmt.Errorf("create symlink %q -> %q: %w", target, hdr.Linkname, err)
			}
		default:
			return fmt.Errorf("unsupported tar entry type for %q: %d", hdr.Name, hdr.Typeflag)
		}
	}
}

// ComputeDigest computes the sha256 digest of raw tar bytes.
func ComputeDigest(tarBytes []byte) string {
	sum := sha256.Sum256(tarBytes)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// StoreLayerTar writes the tar bytes to layers/<sha256...> and returns digest/path.
func StoreLayerTar(paths store.Paths, tarBytes []byte) (string, string, error) {
	digest := ComputeDigest(tarBytes)
	layerPath, err := store.LayerTarPath(paths, digest)
	if err != nil {
		return "", "", err
	}
	if err := store.WriteFileAtomic(layerPath, tarBytes, 0o644); err != nil {
		return "", "", err
	}
	return digest, layerPath, nil
}

func collectDirEntries(rootAbs string, dirAbs string, relSet map[string]struct{}) error {
	return filepath.WalkDir(dirAbs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ensureWithinRoot(rootAbs, path); err != nil {
			return err
		}
		rel, err := filepath.Rel(rootAbs, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		relSet[rel] = struct{}{}
		return nil
	})
}

func writeTarEntry(tw *tar.Writer, rootAbs string, fullPath string, rel string) error {
	info, err := os.Lstat(fullPath)
	if err != nil {
		return fmt.Errorf("lstat %q: %w", fullPath, err)
	}

	linkTarget := ""
	if info.Mode()&os.ModeSymlink != 0 {
		linkTarget, err = os.Readlink(fullPath)
		if err != nil {
			return fmt.Errorf("read symlink %q: %w", fullPath, err)
		}
	}

	hdr, err := tar.FileInfoHeader(info, linkTarget)
	if err != nil {
		return fmt.Errorf("create tar header for %q: %w", fullPath, err)
	}
	hdr.Name = filepath.ToSlash(rel)
	hdr.ModTime = zeroTime
	hdr.AccessTime = zeroTime
	hdr.ChangeTime = zeroTime
	hdr.Uid = 0
	hdr.Gid = 0
	hdr.Uname = ""
	hdr.Gname = ""
	hdr.Format = tar.FormatPAX

	if info.IsDir() && !strings.HasSuffix(hdr.Name, "/") {
		hdr.Name += "/"
	}

	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("write tar header %q: %w", hdr.Name, err)
	}

	if info.Mode().IsRegular() {
		f, err := os.Open(fullPath)
		if err != nil {
			return fmt.Errorf("open file %q: %w", fullPath, err)
		}
		if _, err := io.Copy(tw, f); err != nil {
			_ = f.Close()
			return fmt.Errorf("write file body %q: %w", fullPath, err)
		}
		if err := f.Close(); err != nil {
			return fmt.Errorf("close file %q: %w", fullPath, err)
		}
	}

	return nil
}

func normalizeChangedPath(changed string) (string, error) {
	trimmed := strings.TrimSpace(changed)
	if trimmed == "" {
		return "", fmt.Errorf("changed path is empty")
	}
	rel := filepath.ToSlash(filepath.Clean(trimmed))
	if rel == "." {
		return "", fmt.Errorf("changed path %q is invalid", changed)
	}
	if strings.HasPrefix(rel, "../") || rel == ".." || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("changed path %q must be relative to root", changed)
	}
	return rel, nil
}

func ensureWithinRoot(rootAbs string, target string) error {
	rel, err := filepath.Rel(rootAbs, target)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("outside root")
	}
	return nil
}
