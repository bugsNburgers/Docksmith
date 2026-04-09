#!/bin/sh
set -eu

echo "Docksmith sample app"
echo "APP_MESSAGE=${APP_MESSAGE:-unset}"

if [ -f /workspace/app/build-info.txt ]; then
  IFS= read -r BUILD_INFO < /workspace/app/build-info.txt || true
else
  BUILD_INFO="missing"
fi
echo "BUILD_INFO=${BUILD_INFO}"

if [ -f /workspace/app/message.txt ]; then
  IFS= read -r MSG_FILE < /workspace/app/message.txt || true
else
  MSG_FILE="missing"
fi
echo "MESSAGE_FILE=${MSG_FILE}"

if [ -n "${WRITE_PROOF_PATH:-}" ]; then
  echo "proof-from-container" > "${WRITE_PROOF_PATH}"
  echo "WROTE_PROOF=${WRITE_PROOF_PATH}"
fi
