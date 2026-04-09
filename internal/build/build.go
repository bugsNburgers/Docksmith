package build

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	buildcache "docksmith/internal/cache"
	"docksmith/internal/image"
	"docksmith/internal/layer"
	"docksmith/internal/parser"
	runtimeexec "docksmith/internal/runtime"
	"docksmith/internal/store"
)

// Options contains the CLI inputs for a build invocation.
type Options struct {
	Tag         string
	NoCache     bool
	ContextPath string
}

// RunStepOptions captures process execution options for build RUN steps.
type RunStepOptions struct {
	RootFS  string
	WorkDir string
	Env     []string
	Command []string
}

// RunStep executes a RUN layer step through the shared Linux isolation primitive.
func RunStep(opts RunStepOptions) (runtimeexec.ExecResult, error) {
	return runtimeexec.ExecIsolated(runtimeexec.ExecOptions{
		RootFS:  opts.RootFS,
		WorkDir: opts.WorkDir,
		Env:     opts.Env,
		Command: opts.Command,
	})
}

type snapshotEntry struct {
	Mode     fs.FileMode
	Size     int64
	Hash     string
	Linkname string
	IsDir    bool
}

type buildState struct {
	config image.ManifestConfig
}

// Run performs an end-to-end local build from a Docksmithfile context.
func Run(opts Options) error {
	paths, err := store.OpenDefault()
	if err != nil {
		return err
	}
	return runWithPathsAndOutput(opts, paths, time.Now().UTC(), os.Stdout)
}

func runWithPaths(opts Options, paths store.Paths, now time.Time) error {
	return runWithPathsAndOutput(opts, paths, now, io.Discard)
}

func runWithPathsAndOutput(opts Options, paths store.Paths, now time.Time, out io.Writer) error {
	if out == nil {
		out = io.Discard
	}
	buildStart := time.Now()

	if strings.TrimSpace(opts.Tag) == "" {
		return errors.New("build tag is required in name:tag form")
	}
	name, tag, err := store.ParseImageRef(opts.Tag)
	if err != nil {
		return fmt.Errorf("parse target image tag: %w", err)
	}

	contextAbs, err := filepath.Abs(opts.ContextPath)
	if err != nil {
		return fmt.Errorf("resolve build context %q: %w", opts.ContextPath, err)
	}
	contextInfo, err := os.Stat(contextAbs)
	if err != nil {
		return fmt.Errorf("stat build context %q: %w", contextAbs, err)
	}
	if !contextInfo.IsDir() {
		return fmt.Errorf("build context %q is not a directory", contextAbs)
	}

	docksmithfilePath := filepath.Join(contextAbs, "Docksmithfile")
	instructions, err := parser.ParseFile(docksmithfilePath)
	if err != nil {
		return fmt.Errorf("failed to parse Docksmithfile at %q: %w", docksmithfilePath, err)
	}
	if len(instructions) == 0 {
		return errors.New("Docksmithfile is empty")
	}
	if instructions[0].Type != parser.InstructionFrom {
		return fmt.Errorf("line %d: first instruction must be FROM", instructions[0].Line)
	}

	totalSteps := len(instructions)
	fmt.Fprintf(out, "Step 1/%d %s\n", totalSteps, strings.TrimSpace(instructions[0].Raw))

	baseManifest, err := resolveBaseManifest(paths, instructions[0].Args[0])
	if err != nil {
		return err
	}

	workingRoot, err := os.MkdirTemp("", "docksmith-build-root-*")
	if err != nil {
		return fmt.Errorf("create temporary build root: %w", err)
	}
	defer os.RemoveAll(workingRoot)

	if err := assembleBaseRoot(paths, workingRoot, baseManifest.Layers); err != nil {
		return err
	}

	state := buildState{config: cloneConfig(baseManifest.Config)}
	if state.config.WorkingDir == "" {
		state.config.WorkingDir = "/"
	}
	newLayers := make([]image.ManifestLayer, 0)
	previousLayerDigest := baseManifest.Digest
	layerProducingSteps := 0
	cacheHitSteps := 0

	var cacheIndex *buildcache.Index
	if !opts.NoCache {
		cacheIndex, err = buildcache.LoadIndex(paths)
		if err != nil {
			return err
		}
	}
	cacheDirty := false
	cacheCascadeMiss := false

	for i, inst := range instructions[1:] {
		stepNo := i + 2
		stepLabel := strings.TrimSpace(inst.Raw)
		switch inst.Type {
		case parser.InstructionWorkdir:
			fmt.Fprintf(out, "Step %d/%d %s\n", stepNo, totalSteps, stepLabel)
			state.config.WorkingDir = resolveWorkDir(state.config.WorkingDir, inst.Args[0])
		case parser.InstructionEnv:
			fmt.Fprintf(out, "Step %d/%d %s\n", stepNo, totalSteps, stepLabel)
			state.config.Env = upsertEnv(state.config.Env, inst.Args[0])
		case parser.InstructionCmd:
			fmt.Fprintf(out, "Step %d/%d %s\n", stepNo, totalSteps, stepLabel)
			state.config.Cmd = append([]string(nil), inst.Args...)
		case parser.InstructionCopy:
			layerProducingSteps++
			stepStart := time.Now()
			cacheState := "CACHE MISS"
			copyHash, err := computeCopyInputHash(contextAbs, inst.Args[0])
			if err != nil {
				return fmt.Errorf("line %d: %w", inst.Line, err)
			}
			cacheKey := buildcache.ComputeKey(buildcache.KeyInput{
				PreviousLayerDigest: previousLayerDigest,
				RawInstruction:      inst.Raw,
				WorkDir:             state.config.WorkingDir,
				Env:                 sortedEnv(state.config.Env),
				CopyContentHash:     copyHash,
			})
			if !opts.NoCache && !cacheCascadeMiss {
				layerInfo, hit, err := lookupCacheLayer(paths, cacheIndex, cacheKey)
				if err != nil {
					return fmt.Errorf("line %d: %w", inst.Line, err)
				}
				if hit {
					cacheState = "CACHE HIT"
					cacheHitSteps++
					if err := applyLayerToWorkingRoot(paths, workingRoot, layerInfo.Digest); err != nil {
						return fmt.Errorf("line %d: %w", inst.Line, err)
					}
					newLayers = append(newLayers, layerInfo)
					previousLayerDigest = layerInfo.Digest
					fmt.Fprintf(out, "Step %d/%d %s [%s] %s\n", stepNo, totalSteps, stepLabel, cacheState, formatDuration(time.Since(stepStart)))
					continue
				}
				cacheCascadeMiss = true
			}

			if err := ensureWorkDirExists(workingRoot, state.config.WorkingDir); err != nil {
				return err
			}
			changed, err := applyCopyInstruction(contextAbs, workingRoot, state.config.WorkingDir, inst.Args[0], inst.Args[1])
			if err != nil {
				return fmt.Errorf("line %d: %w", inst.Line, err)
			}
			layerInfo, err := buildLayerFromChangedPaths(paths, workingRoot, changed, inst.Raw)
			if err != nil {
				return fmt.Errorf("line %d: %w", inst.Line, err)
			}
			newLayers = append(newLayers, layerInfo)
			previousLayerDigest = layerInfo.Digest
			if !opts.NoCache {
				cacheIndex.Put(cacheKey, buildcache.Entry{
					LayerDigest: layerInfo.Digest,
					LayerSize:   layerInfo.Size,
					CreatedBy:   layerInfo.CreatedBy,
				})
				cacheDirty = true
			}
			fmt.Fprintf(out, "Step %d/%d %s [%s] %s\n", stepNo, totalSteps, stepLabel, cacheState, formatDuration(time.Since(stepStart)))
		case parser.InstructionRun:
			layerProducingSteps++
			stepStart := time.Now()
			cacheState := "CACHE MISS"
			cacheKey := buildcache.ComputeKey(buildcache.KeyInput{
				PreviousLayerDigest: previousLayerDigest,
				RawInstruction:      inst.Raw,
				WorkDir:             state.config.WorkingDir,
				Env:                 sortedEnv(state.config.Env),
			})
			if !opts.NoCache && !cacheCascadeMiss {
				layerInfo, hit, err := lookupCacheLayer(paths, cacheIndex, cacheKey)
				if err != nil {
					return fmt.Errorf("line %d: %w", inst.Line, err)
				}
				if hit {
					cacheState = "CACHE HIT"
					cacheHitSteps++
					if err := applyLayerToWorkingRoot(paths, workingRoot, layerInfo.Digest); err != nil {
						return fmt.Errorf("line %d: %w", inst.Line, err)
					}
					newLayers = append(newLayers, layerInfo)
					previousLayerDigest = layerInfo.Digest
					fmt.Fprintf(out, "Step %d/%d %s [%s] %s\n", stepNo, totalSteps, stepLabel, cacheState, formatDuration(time.Since(stepStart)))
					continue
				}
				cacheCascadeMiss = true
			}

			if err := ensureWorkDirExists(workingRoot, state.config.WorkingDir); err != nil {
				return err
			}
			before, err := snapshotTree(workingRoot)
			if err != nil {
				return err
			}

			result, err := RunStep(RunStepOptions{
				RootFS:  workingRoot,
				WorkDir: state.config.WorkingDir,
				Env:     state.config.Env,
				Command: []string{"/bin/sh", "-c", inst.Args[0]},
			})
			if err != nil {
				return fmt.Errorf("line %d: RUN failed to start: %w", inst.Line, err)
			}
			if result.ExitCode != 0 {
				return fmt.Errorf("line %d: RUN exited with code %d. Review command and filesystem state.\nstdout:\n%s\nstderr:\n%s", inst.Line, result.ExitCode, result.Stdout, result.Stderr)
			}

			after, err := snapshotTree(workingRoot)
			if err != nil {
				return err
			}
			changed := diffSnapshots(before, after)
			layerInfo, err := buildLayerFromChangedPaths(paths, workingRoot, changed, inst.Raw)
			if err != nil {
				return fmt.Errorf("line %d: %w", inst.Line, err)
			}
			newLayers = append(newLayers, layerInfo)
			previousLayerDigest = layerInfo.Digest
			if !opts.NoCache {
				cacheIndex.Put(cacheKey, buildcache.Entry{
					LayerDigest: layerInfo.Digest,
					LayerSize:   layerInfo.Size,
					CreatedBy:   layerInfo.CreatedBy,
				})
				cacheDirty = true
			}
			fmt.Fprintf(out, "Step %d/%d %s [%s] %s\n", stepNo, totalSteps, stepLabel, cacheState, formatDuration(time.Since(stepStart)))
		default:
			return fmt.Errorf("line %d: unsupported instruction %s in build flow", inst.Line, inst.Type)
		}
	}

	if !opts.NoCache && cacheDirty {
		if err := cacheIndex.Save(paths); err != nil {
			return err
		}
	}

	fullCacheHit := !opts.NoCache && layerProducingSteps > 0 && cacheHitSteps == layerProducingSteps
	existingTarget := readExistingTargetManifest(paths, name, tag)

	finalLayers := append(append([]image.ManifestLayer(nil), baseManifest.Layers...), newLayers...)
	manifest := image.Manifest{
		Name:    name,
		Tag:     tag,
		Created: image.ResolveCreated(existingTarget, fullCacheHit, now),
		Config:  state.config,
		Layers:  finalLayers,
	}
	written, _, err := image.WriteManifest(paths, manifest)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "Build succeeded %s:%s %s in %s\n", written.Name, written.Tag, written.Digest, formatDuration(time.Since(buildStart)))
	return nil
}

func resolveBaseManifest(paths store.Paths, fromArg string) (image.Manifest, error) {
	ref := strings.TrimSpace(fromArg)
	if ref == "" {
		return image.Manifest{}, errors.New("FROM requires image reference")
	}
	if !strings.Contains(ref, ":") {
		ref += ":latest"
	}
	name, tag, err := store.ParseImageRef(ref)
	if err != nil {
		return image.Manifest{}, fmt.Errorf("invalid FROM image %q: %w", fromArg, err)
	}
	manifestPath, err := store.ImageManifestPath(paths, name, tag)
	if err != nil {
		return image.Manifest{}, err
	}
	manifest, err := image.ReadManifest(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return image.Manifest{}, fmt.Errorf("FROM image %q not found in local store", ref)
		}
		return image.Manifest{}, err
	}
	return manifest, nil
}

func assembleBaseRoot(paths store.Paths, workingRoot string, layersIn []image.ManifestLayer) error {
	for _, layerMeta := range layersIn {
		layerPath, err := store.LayerTarPath(paths, layerMeta.Digest)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(layerPath)
		if err != nil {
			return fmt.Errorf("read layer %q: %w", layerMeta.Digest, err)
		}
		if err := layer.ExtractTar(workingRoot, data); err != nil {
			return fmt.Errorf("extract layer %q: %w", layerMeta.Digest, err)
		}
	}
	return nil
}

func cloneConfig(in image.ManifestConfig) image.ManifestConfig {
	return image.ManifestConfig{
		Env:        append([]string(nil), in.Env...),
		Cmd:        append([]string(nil), in.Cmd...),
		WorkingDir: in.WorkingDir,
	}
}

func resolveWorkDir(current string, next string) string {
	if current == "" {
		current = "/"
	}
	next = strings.TrimSpace(next)
	if next == "" {
		return current
	}
	if strings.HasPrefix(next, "/") {
		return path.Clean(next)
	}
	return path.Clean(path.Join(current, next))
}

func upsertEnv(env []string, entry string) []string {
	parts := strings.SplitN(entry, "=", 2)
	key := parts[0]
	value := parts[1]

	byKey := make(map[string]string, len(env)+1)
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok {
			byKey[k] = v
		}
	}
	byKey[key] = value

	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+byKey[k])
	}
	return out
}

func ensureWorkDirExists(workingRoot string, workDir string) error {
	if strings.TrimSpace(workDir) == "" {
		workDir = "/"
	}
	if !strings.HasPrefix(workDir, "/") {
		workDir = "/" + workDir
	}
	hostPath := filepath.Join(workingRoot, filepath.FromSlash(strings.TrimPrefix(path.Clean(workDir), "/")))
	if err := os.MkdirAll(hostPath, 0o755); err != nil {
		return fmt.Errorf("create WORKDIR %q: %w", workDir, err)
	}
	return nil
}

func applyCopyInstruction(contextRoot string, workingRoot string, workDir string, srcArg string, destArg string) ([]string, error) {
	hasWildcard := strings.ContainsAny(srcArg, "*?[")
	if hasWildcard {
		matches, err := expandCopySources(contextRoot, srcArg)
		if err != nil {
			return nil, err
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("COPY source pattern %q matched no files", srcArg)
		}

		containerDest := resolveContainerPath(workDir, destArg)
		destHost := filepath.Join(workingRoot, filepath.FromSlash(strings.TrimPrefix(containerDest, "/")))
		if st, err := os.Stat(destHost); err == nil && !st.IsDir() {
			return nil, fmt.Errorf("COPY destination %q must be a directory when source uses globs", destArg)
		}
		if err := os.MkdirAll(destHost, 0o755); err != nil {
			return nil, fmt.Errorf("create COPY destination %q: %w", destArg, err)
		}

		changed := make([]string, 0)
		for _, relMatch := range matches {
			srcAbs := filepath.Join(contextRoot, filepath.FromSlash(relMatch))
			info, err := os.Lstat(srcAbs)
			if err != nil {
				return nil, fmt.Errorf("stat COPY source %q: %w", relMatch, err)
			}
			targetRoot := filepath.Join(destHost, filepath.FromSlash(relMatch))
			if info.IsDir() {
				if err := copyTree(srcAbs, targetRoot, &changed, filepath.Clean(workingRoot)); err != nil {
					return nil, err
				}
				if len(changed) == 0 {
					changed = append(changed, relativeToRoot(filepath.Clean(workingRoot), targetRoot))
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(targetRoot), 0o755); err != nil {
				return nil, fmt.Errorf("create COPY destination parent %q: %w", filepath.Dir(targetRoot), err)
			}
			if err := copyOne(srcAbs, targetRoot); err != nil {
				return nil, err
			}
			changed = append(changed, relativeToRoot(filepath.Clean(workingRoot), targetRoot))
		}
		return dedupeSorted(changed), nil
	}

	srcRel := filepath.Clean(srcArg)
	if srcRel == "." || filepath.IsAbs(srcRel) || strings.HasPrefix(srcRel, "..") {
		return nil, fmt.Errorf("COPY source %q must be a relative path inside context", srcArg)
	}
	srcAbs := filepath.Join(contextRoot, srcRel)
	if err := ensureWithin(filepath.Clean(contextRoot), srcAbs); err != nil {
		return nil, fmt.Errorf("COPY source %q escapes context", srcArg)
	}
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return nil, fmt.Errorf("stat COPY source %q: %w", srcArg, err)
	}

	containerDest := resolveContainerPath(workDir, destArg)
	destHost := filepath.Join(workingRoot, filepath.FromSlash(strings.TrimPrefix(containerDest, "/")))

	changed := make([]string, 0)
	if info.IsDir() {
		baseName := filepath.Base(srcRel)
		targetRoot := destHost
		if strings.HasSuffix(destArg, "/") {
			targetRoot = filepath.Join(destHost, baseName)
		}
		if err := copyTree(srcAbs, targetRoot, &changed, filepath.Clean(workingRoot)); err != nil {
			return nil, err
		}
		if len(changed) == 0 {
			changed = append(changed, relativeToRoot(filepath.Clean(workingRoot), targetRoot))
		}
		return dedupeSorted(changed), nil
	}

	finalTarget := destHost
	if strings.HasSuffix(destArg, "/") {
		finalTarget = filepath.Join(destHost, filepath.Base(srcRel))
	} else if st, err := os.Stat(destHost); err == nil && st.IsDir() {
		finalTarget = filepath.Join(destHost, filepath.Base(srcRel))
	}
	if err := os.MkdirAll(filepath.Dir(finalTarget), 0o755); err != nil {
		return nil, fmt.Errorf("create COPY destination parent %q: %w", filepath.Dir(finalTarget), err)
	}
	if err := copyOne(srcAbs, finalTarget); err != nil {
		return nil, err
	}
	changed = append(changed, relativeToRoot(filepath.Clean(workingRoot), finalTarget))
	return dedupeSorted(changed), nil
}

func expandCopySources(contextRoot string, pattern string) ([]string, error) {
	normalizedPattern, err := normalizeCopyPattern(pattern)
	if err != nil {
		return nil, err
	}

	matches := make([]string, 0)
	err = filepath.WalkDir(contextRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == contextRoot {
			return nil
		}
		if err := ensureWithin(contextRoot, p); err != nil {
			return err
		}
		rel := filepath.ToSlash(relativeToRoot(contextRoot, p))
		if globMatch(normalizedPattern, rel) {
			matches = append(matches, rel)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk context for COPY pattern %q: %w", pattern, err)
	}
	return dedupeSorted(matches), nil
}

func normalizeCopyPattern(pattern string) (string, error) {
	p := filepath.ToSlash(strings.TrimSpace(pattern))
	if p == "" {
		return "", fmt.Errorf("COPY source pattern is empty")
	}
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("COPY source pattern %q must be relative to build context", pattern)
	}
	parts := strings.Split(p, "/")
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", fmt.Errorf("COPY source pattern %q escapes build context", pattern)
		}
	}
	return path.Clean(p), nil
}

func globMatch(pattern string, target string) bool {
	pp := splitPathSegments(pattern)
	tt := splitPathSegments(target)
	return globMatchSegments(pp, tt)
}

func splitPathSegments(v string) []string {
	v = strings.Trim(v, "/")
	if v == "" {
		return nil
	}
	return strings.Split(v, "/")
}

func globMatchSegments(pattern []string, target []string) bool {
	if len(pattern) == 0 {
		return len(target) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(target); i++ {
			if globMatchSegments(pattern[1:], target[i:]) {
				return true
			}
		}
		return false
	}
	if len(target) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], target[0])
	if err != nil || !ok {
		return false
	}
	return globMatchSegments(pattern[1:], target[1:])
}

func buildLayerFromChangedPaths(paths store.Paths, workingRoot string, changed []string, createdBy string) (image.ManifestLayer, error) {
	tarBytes, err := layer.CreateDeltaTar(workingRoot, changed)
	if err != nil {
		return image.ManifestLayer{}, err
	}
	digest, _, err := layer.StoreLayerTar(paths, tarBytes)
	if err != nil {
		return image.ManifestLayer{}, err
	}
	return image.ManifestLayer{
		Digest:    digest,
		Size:      int64(len(tarBytes)),
		CreatedBy: createdBy,
	}, nil
}

func copyTree(srcDir string, dstDir string, changed *[]string, root string) error {
	return filepath.WalkDir(srcDir, func(srcPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcDir, srcPath)
		if err != nil {
			return err
		}
		if rel == "." {
			if err := os.MkdirAll(dstDir, 0o755); err != nil {
				return err
			}
			*changed = append(*changed, relativeToRoot(root, dstDir))
			return nil
		}
		dstPath := filepath.Join(dstDir, rel)
		if d.IsDir() {
			if err := os.MkdirAll(dstPath, 0o755); err != nil {
				return err
			}
			*changed = append(*changed, relativeToRoot(root, dstPath))
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return err
		}
		if err := copyOne(srcPath, dstPath); err != nil {
			return err
		}
		*changed = append(*changed, relativeToRoot(root, dstPath))
		return nil
	})
}

func copyOne(src string, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		linkTarget, err := os.Readlink(src)
		if err != nil {
			return err
		}
		_ = os.Remove(dst)
		return os.Symlink(linkTarget, dst)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("COPY source %q is not a regular file or directory", src)
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return nil
}

func resolveContainerPath(workDir string, target string) string {
	if strings.TrimSpace(workDir) == "" {
		workDir = "/"
	}
	target = strings.TrimSpace(target)
	if target == "" {
		target = "."
	}
	if strings.HasPrefix(target, "/") {
		return path.Clean(target)
	}
	return path.Clean(path.Join(workDir, target))
}

func relativeToRoot(root string, absPath string) string {
	rel, err := filepath.Rel(root, absPath)
	if err != nil {
		return filepath.ToSlash(absPath)
	}
	return filepath.ToSlash(rel)
}

func dedupeSorted(values []string) []string {
	set := make(map[string]struct{}, len(values))
	for _, v := range values {
		if v == "" || v == "." {
			continue
		}
		set[filepath.ToSlash(filepath.Clean(v))] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for v := range set {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func sortedEnv(env []string) []string {
	out := append([]string(nil), env...)
	sort.Strings(out)
	return out
}

func lookupCacheLayer(paths store.Paths, idx *buildcache.Index, key string) (image.ManifestLayer, bool, error) {
	if idx == nil {
		return image.ManifestLayer{}, false, nil
	}
	entry, ok := idx.Lookup(key)
	if !ok {
		return image.ManifestLayer{}, false, nil
	}
	if entry.LayerDigest == "" {
		return image.ManifestLayer{}, false, nil
	}
	layerPath, err := store.LayerTarPath(paths, entry.LayerDigest)
	if err != nil {
		return image.ManifestLayer{}, false, err
	}
	if _, err := os.Stat(layerPath); err != nil {
		if os.IsNotExist(err) {
			return image.ManifestLayer{}, false, nil
		}
		return image.ManifestLayer{}, false, fmt.Errorf("stat cached layer %q: %w", entry.LayerDigest, err)
	}
	return image.ManifestLayer{Digest: entry.LayerDigest, Size: entry.LayerSize, CreatedBy: entry.CreatedBy}, true, nil
}

func applyLayerToWorkingRoot(paths store.Paths, workingRoot string, digest string) error {
	layerPath, err := store.LayerTarPath(paths, digest)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(layerPath)
	if err != nil {
		return fmt.Errorf("read cached layer %q: %w", digest, err)
	}
	if err := layer.ExtractTar(workingRoot, data); err != nil {
		return fmt.Errorf("extract cached layer %q: %w", digest, err)
	}
	return nil
}

func computeCopyInputHash(contextRoot string, srcArg string) (string, error) {
	files, err := resolveCopySourceFilesForHash(contextRoot, srcArg)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, absPath := range files {
		info, err := os.Lstat(absPath)
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(absPath)
			if err != nil {
				return "", err
			}
			if _, err := io.WriteString(h, target); err != nil {
				return "", err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(absPath)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func resolveCopySourceFilesForHash(contextRoot string, srcArg string) ([]string, error) {
	contextRoot = filepath.Clean(contextRoot)
	hasWildcard := strings.ContainsAny(srcArg, "*?[")
	if hasWildcard {
		matches, err := expandCopySources(contextRoot, srcArg)
		if err != nil {
			return nil, err
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("COPY source pattern %q matched no files", srcArg)
		}
		files := make([]string, 0)
		for _, relMatch := range matches {
			abs := filepath.Join(contextRoot, filepath.FromSlash(relMatch))
			info, err := os.Lstat(abs)
			if err != nil {
				return nil, fmt.Errorf("stat COPY source %q: %w", relMatch, err)
			}
			if info.IsDir() {
				dirFiles, err := listRegularFiles(abs)
				if err != nil {
					return nil, err
				}
				files = append(files, dirFiles...)
				continue
			}
			files = append(files, abs)
		}
		return dedupeAbsoluteSorted(files), nil
	}

	srcRel := filepath.Clean(srcArg)
	if srcRel == "." || filepath.IsAbs(srcRel) || strings.HasPrefix(srcRel, "..") {
		return nil, fmt.Errorf("COPY source %q must be a relative path inside context", srcArg)
	}
	srcAbs := filepath.Join(contextRoot, srcRel)
	if err := ensureWithin(contextRoot, srcAbs); err != nil {
		return nil, fmt.Errorf("COPY source %q escapes context", srcArg)
	}
	info, err := os.Lstat(srcAbs)
	if err != nil {
		return nil, fmt.Errorf("stat COPY source %q: %w", srcArg, err)
	}
	if info.IsDir() {
		return listRegularFiles(srcAbs)
	}
	return []string{srcAbs}, nil
}

func listRegularFiles(root string) ([]string, error) {
	files := make([]string, 0)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dedupeAbsoluteSorted(files), nil
}

func dedupeAbsoluteSorted(paths []string) []string {
	set := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		set[filepath.Clean(p)] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func readExistingTargetManifest(paths store.Paths, name string, tag string) *image.Manifest {
	manifestPath, err := store.ImageManifestPath(paths, name, tag)
	if err != nil {
		return nil
	}
	manifest, err := image.ReadManifest(manifestPath)
	if err != nil {
		return nil
	}
	return &manifest
}

func formatDuration(d time.Duration) string {
	if d < time.Millisecond {
		return d.Round(time.Microsecond).String()
	}
	return d.Round(time.Millisecond).String()
}

func ensureWithin(root string, target string) error {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("outside root")
	}
	return nil
}

func snapshotTree(root string) (map[string]snapshotEntry, error) {
	result := make(map[string]snapshotEntry)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel := relativeToRoot(root, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := snapshotEntry{Mode: info.Mode(), Size: info.Size(), IsDir: info.IsDir()}
		if info.Mode()&os.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			entry.Linkname = link
		}
		if info.Mode().IsRegular() {
			hash, err := fileSHA256(p)
			if err != nil {
				return err
			}
			entry.Hash = hash
		}
		result[rel] = entry
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func diffSnapshots(before map[string]snapshotEntry, after map[string]snapshotEntry) []string {
	changed := make([]string, 0)
	for rel, next := range after {
		prev, ok := before[rel]
		if !ok || prev != next {
			changed = append(changed, rel)
		}
	}
	sort.Strings(changed)
	return changed
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
