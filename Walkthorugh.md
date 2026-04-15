Docksmith is basically “a tiny offline Docker” written in Go: it can **import a base image from local files**, **build a new image from a Docksmithfile**, **list images**, **run an image in a simple isolated filesystem**, and **delete images**. The whole project is in main.go plus the packages under internal.

**What’s an “image” in this project?**
- An **image = manifest + layers**
- **Manifest** = a JSON file describing name/tag, config (env/cmd/workdir), and an ordered list of layers. See manifest.go
- **Layer** = a tar file that contains “changes” (files/dirs/symlinks). Layers are applied in order to “build up” a filesystem. See layer.go
- Everything is stored locally under `~/.docksmith/` (images, layers, cache). See store.go

**Project layout (what each folder does)**
- main.go: CLI wiring. Reads your command (`build`, `import`, `images`, `run`, `rmi`) and calls internal packages.
- store.go: Creates/uses `~/.docksmith` layout + validates `name:tag` + atomic file writes.
- parser.go: Parses Docksmithfile (a tiny strict Dockerfile-like format).
- build.go: The build engine (the “do the steps, make layers, write manifest” brain).
- layer.go: Makes deterministic tar layers + extracts them.
- image: Manifests, import bundles, list images, remove images.
- cache.go: Build cache index and cache key hashing.
- runtime: Running images by extracting layers then `chroot`-executing a command. See runtime.go and isolation_linux.go

**Docksmithfile (the “recipe”)**
Supported instructions are: `FROM`, `WORKDIR`, `ENV`, `COPY`, `RUN`, `CMD`. That parser is strict: unknown instruction = error. See parser.go. Example used by the demo is in Docksmithfile.

## Step-by-step: what happens when you run `docksmith build`
Entry point: `docksmith build -t name:tag <contextDir>` goes:
1. CLI parses args in `runBuild()` → calls `build.Run(...)`. See main.go
2. `build.Run` opens the local store (creates `~/.docksmith/...` if missing). See `store.OpenDefault()` in store.go
3. It reads `<contextDir>/Docksmithfile` and parses it into a list of instructions (each with `Type`, `Args`, `Raw`, `Line`). See parser.go
4. It requires the first line to be `FROM ...`. That base image must already exist locally (offline-only). See `resolveBaseManifest()` in build.go
5. It creates a temporary folder (a fake “container filesystem”) and **assembles the base image** by extracting each base layer tar into that temp root. See `assembleBaseRoot()` + `layer.ExtractTar()` in build.go and layer.go
6. It tracks “image config state” while processing lines:
   - `WORKDIR` updates `state.config.WorkingDir`
   - `ENV` updates `state.config.Env`
   - `CMD` updates `state.config.Cmd`
7. For steps that change files (`COPY`, `RUN`), it creates a new layer (or reuses one from cache):
   - **Cache key** is based on: previous layer digest, raw instruction text, workdir, env, plus (for `COPY`) a hash of the input files. See cache.go and `computeCopyInputHash()` in build.go
   - If cache hit: it just extracts the cached layer tar into the working root and appends that layer to the output image.
   - If cache miss:
     - `COPY`: copies files from context into the working root (supports `*` and `**` globs, rejects escaping the context), then tars only the changed paths into a deterministic layer tar, stores it under `~/.docksmith/layers/sha256:...`. See `applyCopyInstruction()` in build.go and layer storage in layer.go
     - `RUN`: snapshots the filesystem before, runs the command inside the working root using `chroot`, snapshots after, diffs the snapshots to get “changed paths”, then stores a delta tar layer. See `snapshotTree()`, `diffSnapshots()`, and `RunStep()` in build.go plus isolation in isolation_linux.go
   - “Cache cascade”: once any layer-producing step misses, later ones are forced to miss too (so later steps can’t incorrectly reuse cache built on an older filesystem). See `cacheCascadeMiss` logic in build.go
8. At the end, it writes the final manifest:
   - Final layers = base layers + new layers
   - Manifest digest is computed canonically (hash JSON with digest field blanked, then write digest). See manifest.go
   - Manifest is stored at `~/.docksmith/images/<name>/<tag>.json` using atomic write. See store.go
9. It prints the “Step N/M … [CACHE HIT/MISS]” lines and a final “Build succeeded …” line. See build.go

## Step-by-step: what happens when you run `docksmith run`
Entry point: `docksmith run name:tag [-e KEY=VALUE ...] [optional command...]` goes:
1. CLI parses args in `runRun()` → calls `runtime.Run(...)`. See main.go
2. `runtime.Run` loads the manifest JSON for that image from `~/.docksmith/images/...`. See runtime.go
3. It creates a temp root dir and extracts **all layers in order** into it. See runtime.go + layer.go
4. It decides what command to run:
   - If you provided a command on CLI, it uses that
   - Else it uses the manifest `CMD`
   - If neither exists: error
5. It merges environment variables: image env + `-e` overrides (overrides win, output sorted). See `mergeRuntimeEnv()` in runtime.go
6. It runs the command using the same isolation primitive as build `RUN`: `chroot` into the extracted root and execute. See isolation_linux.go
7. It prints stdout/stderr + `exit code: N`.

## Step-by-step: what happens when you run `docksmith import`
Entry point: `docksmith import <bundleDir>...` goes:
1. CLI calls `image.ImportBundles(...)`. See main.go
2. Each bundle directory must contain:
   - manifest.json
   - `layers/<sha256:digest>` files for every layer in that manifest
3. Import does:
   - Read manifest.json
   - Recompute the canonical digest and verify it matches (if provided)
   - Copy each layer file into `~/.docksmith/layers/sha256:...`
   - Write the manifest into `~/.docksmith/images/...` (using canonical digest). See import.go

## Step-by-step: `images` and `rmi`
- `docksmith images`: walks `~/.docksmith/images`, reads each manifest JSON, prints a table. See image.go
- `docksmith rmi name:tag`: deletes the manifest and then tries to delete each listed layer file (warns if layer file missing). See image.go and CLI output in main.go

## The demo you’re supposed to explain tomorrow (the “story”)
Run script: demo.sh
1. Picks `sudo go run ...` if you’re not root (because `chroot` needs root/CAP_SYS_CHROOT).
2. Builds an offline base image bundle via prepare-base-bundle.sh:
   - It creates a tiny root filesystem containing sh and its required shared libraries
   - Packs it into a tar layer + writes a matching manifest.json
3. Imports that base bundle (`demo-base:latest`) into `~/.docksmith`.
4. Builds the sample image twice:
   - First build: cache misses
   - Second build: cache hits
5. Modifies a source file, rebuilds, then runs the image:
   - The container’s command is from `CMD` in Docksmithfile
   - That script prints env + reads files inside the container. See run-app.sh
6. Runs with `-e APP_MESSAGE=...` override to prove env override works.
7. Isolation check: tries writing a “proof file” inside the container root; verifies it does NOT show up on the host.
8. Removes the image (`rmi`).

**One-liner you can say out loud**
- “Docksmith is a Go program that builds and runs Docker-like images locally, without pulling anything from the internet, by storing filesystem layers as tar files in `~/.docksmith` and using Linux `chroot` to run commands inside that filesystem.”

If you want, I can also give you a 60-second “presentation script” (exact sentences to say) tailored to your class level, or a quick Q&A cheat sheet (“what if they ask why chroot isn’t real Docker?”).