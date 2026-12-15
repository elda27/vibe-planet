#!/usr/bin/env bash
set -euo pipefail

export PATH="$PATH:/usr/local/go/bin:${HOME}/go/bin"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../../.." && pwd)"

if ! command -v go >/dev/null 2>&1; then
  echo "error: go binary not found in PATH" >&2
  exit 1
fi

CMD="${1:-report}"
shift || true

cd "${REPO_ROOT}"

case "${CMD}" in
  sync|check|report)
    exec go run ./cmd/owasp-cov "${CMD}" "$@"
    ;;
  uncovered)
    exec go run ./cmd/owasp-cov report --uncovered "$@"
    ;;
  *)
    echo "Usage: $0 {sync|check|report|uncovered} [flags]" >&2
    exit 2
    ;;
esac
