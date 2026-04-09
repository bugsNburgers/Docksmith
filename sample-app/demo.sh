#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}"

if [[ "$(id -u)" -eq 0 ]]; then
  DOCKSMITH_RUN=(go run ./cmd/docksmith)
else
  DOCKSMITH_RUN=(sudo go run ./cmd/docksmith)
fi

echo "Preparing offline base bundle"
./sample-app/scripts/prepare-base-bundle.sh

echo "Importing offline base image"
"${DOCKSMITH_RUN[@]}" import ./sample-app/bundles/demo-base

echo "1) cold build"
"${DOCKSMITH_RUN[@]}" build -t sample:demo ./sample-app

echo "2) warm build"
"${DOCKSMITH_RUN[@]}" build -t sample:demo ./sample-app

echo "3) modify source and rebuild"
echo "hello-from-file-$(date +%s)" > ./sample-app/app/message.txt
"${DOCKSMITH_RUN[@]}" build -t sample:demo ./sample-app

echo "4) images"
"${DOCKSMITH_RUN[@]}" images

echo "5) run"
"${DOCKSMITH_RUN[@]}" run sample:demo

echo "6) run with -e override"
"${DOCKSMITH_RUN[@]}" run -e APP_MESSAGE=override-from-cli sample:demo

echo "7) write file in container and verify isolation"
HOST_PROOF_PATH="${ROOT_DIR}/sample-app/host-proof.txt"
rm -f "${HOST_PROOF_PATH}"
"${DOCKSMITH_RUN[@]}" run -e WRITE_PROOF_PATH=/workspace/app/host-proof.txt sample:demo
if [[ -f "${HOST_PROOF_PATH}" ]]; then
  echo "isolation check: FAIL (host proof file should not exist)"
  exit 1
fi
echo "isolation check: PASS (container write did not appear on host)"

echo "8) rmi"
"${DOCKSMITH_RUN[@]}" rmi sample:demo

echo "Demo completed successfully"
