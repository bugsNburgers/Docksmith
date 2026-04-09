# Docksmith

Docksmith is a local, offline-first image builder and runner implemented in Go.

## Requirements

- Go 1.22 or newer
- Linux (runtime and isolation features will be Linux-oriented in later prompts)

## Local run commands

Show root help:

```bash
go run ./cmd/docksmith
```

Build command shape:

```bash
go run ./cmd/docksmith build -t demo:latest ./path/to/context
```

Build without cache:

```bash
go run ./cmd/docksmith build -t demo:latest --no-cache ./path/to/context
```

Import one or more offline base image bundles:

```bash
go run ./cmd/docksmith import ./bundles/base-alpine ./bundles/base-busybox
```

Bundle format expected by import:

- `manifest.json`
- `layers/<sha256:digest>` files for every layer listed in the manifest

Validate local availability after import:

```bash
go run ./cmd/docksmith images
```

List images:

```bash
go run ./cmd/docksmith images
```

Run image with repeated environment overrides and optional command override:

```bash
go run ./cmd/docksmith run -e APP_ENV=dev -e LOG_LEVEL=debug demo:latest
```

```bash
go run ./cmd/docksmith run -e APP_ENV=dev demo:latest /bin/sh -c "echo hello"
```

Sample app and full demo flow:

```bash
chmod +x ./sample-app/demo.sh
./sample-app/demo.sh
```

Manual one-time preparation and validation commands:

```bash
./sample-app/scripts/prepare-base-bundle.sh
go run ./cmd/docksmith import ./sample-app/bundles/demo-base
go run ./cmd/docksmith build -t sample:demo ./sample-app
go run ./cmd/docksmith run sample:demo
go run ./cmd/docksmith images
```

Remove image:

```bash
go run ./cmd/docksmith rmi demo:latest
```

## Current status

Core local build pipeline, runtime execution, cache engine, image listing/removal, and offline base-image import are implemented.

## Linux compatibility notes

- Supported platform target: Linux (validated on Ubuntu 22.04).
- `RUN` during build and `docksmith run` use a shared chroot-based isolation primitive.
- Chroot requires root or `CAP_SYS_CHROOT`; run commands that execute inside isolation with `sudo` if needed.
- No network fetches are performed during build/run/import. `FROM` resolves local store images only.
