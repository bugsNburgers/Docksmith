#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BUNDLE_DIR="${ROOT_DIR}/sample-app/bundles/demo-base"
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "${WORK_DIR}"' EXIT

ROOTFS_DIR="${WORK_DIR}/rootfs"
mkdir -p "${ROOTFS_DIR}/bin"
cp -L /bin/sh "${ROOTFS_DIR}/bin/sh"

while IFS= read -r lib; do
  [[ -z "${lib}" ]] && continue
  dest="${ROOTFS_DIR}${lib}"
  mkdir -p "$(dirname "${dest}")"
  cp -L "${lib}" "${dest}"
done < <(ldd /bin/sh | awk '{print $3}' | grep '^/' || true)

loader="$(ldd /bin/sh | awk '/ld-linux|ld-musl/{print $1; exit}')"
if [[ -n "${loader}" && -f "${loader}" ]]; then
  dest="${ROOTFS_DIR}${loader}"
  mkdir -p "$(dirname "${dest}")"
  cp -L "${loader}" "${dest}"
fi

mkdir -p "${BUNDLE_DIR}/layers"
LAYER_TAR="${WORK_DIR}/layer.tar"

tar \
  --sort=name \
  --mtime='UTC 1970-01-01' \
  --owner=0 \
  --group=0 \
  --numeric-owner \
  -cf "${LAYER_TAR}" \
  -C "${ROOTFS_DIR}" .

layer_hash="$(sha256sum "${LAYER_TAR}" | awk '{print $1}')"
layer_digest="sha256:${layer_hash}"
cp "${LAYER_TAR}" "${BUNDLE_DIR}/layers/${layer_digest}"
layer_size="$(wc -c < "${LAYER_TAR}" | tr -d ' ')"

manifest_no_digest="{\"name\":\"demo-base\",\"tag\":\"latest\",\"digest\":\"\",\"created\":\"2026-01-01T00:00:00Z\",\"config\":{\"Env\":[],\"Cmd\":[],\"WorkingDir\":\"/\"},\"layers\":[{\"digest\":\"${layer_digest}\",\"size\":${layer_size},\"createdBy\":\"offline-bundle\"}]}"
manifest_hash="$(printf '%s' "${manifest_no_digest}" | sha256sum | awk '{print $1}')"
manifest_digest="sha256:${manifest_hash}"
manifest_final="{\"name\":\"demo-base\",\"tag\":\"latest\",\"digest\":\"${manifest_digest}\",\"created\":\"2026-01-01T00:00:00Z\",\"config\":{\"Env\":[],\"Cmd\":[],\"WorkingDir\":\"/\"},\"layers\":[{\"digest\":\"${layer_digest}\",\"size\":${layer_size},\"createdBy\":\"offline-bundle\"}]}"

printf '%s\n' "${manifest_final}" > "${BUNDLE_DIR}/manifest.json"

echo "Prepared offline base bundle at ${BUNDLE_DIR}"
echo "Layer: ${layer_digest}"
echo "Manifest digest: ${manifest_digest}"
