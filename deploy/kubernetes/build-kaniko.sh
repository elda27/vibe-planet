#!/usr/bin/env bash
set -euo pipefail

# Builds static Linux/amd64 Go binaries + React web UI locally, then builds & pushes
# a reproducible OCI image to your container registry using an ephemeral Kaniko pod in Kubernetes.

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$DIR/../.." && pwd)"
ENV_FILE="${DEPLOY_ENV_FILE:-$DIR/deploy.env}"

_OVERRIDE_NAMESPACE="${VP_NAMESPACE:-}"
_OVERRIDE_REGISTRY="${VP_REGISTRY:-}"
_OVERRIDE_IMAGE_REPO="${VP_IMAGE_REPO:-}"
_OVERRIDE_IMAGE_TAG="${VP_IMAGE_TAG:-}"
_OVERRIDE_HARBOR_NAMESPACE="${VP_HARBOR_NAMESPACE:-}"
_OVERRIDE_HARBOR_SECRET_NAME="${VP_HARBOR_SECRET_NAME:-}"
_OVERRIDE_HARBOR_SECRET_KEY="${VP_HARBOR_SECRET_KEY:-}"
_OVERRIDE_HARBOR_USERNAME="${VP_HARBOR_USERNAME:-}"
_OVERRIDE_GO_BIN_DIR="${VP_GO_BIN_DIR:-}"

if [[ -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
fi

NAMESPACE="${_OVERRIDE_NAMESPACE:-${VP_NAMESPACE:-vibe-planet}}"
REGISTRY="${_OVERRIDE_REGISTRY:-${VP_REGISTRY:-}}"
IMAGE_REPO="${_OVERRIDE_IMAGE_REPO:-${VP_IMAGE_REPO:-${REGISTRY:+${REGISTRY}/library/vibe-planet}}}"
IMAGE_TAG="${1:-${_OVERRIDE_IMAGE_TAG:-${VP_IMAGE_TAG:-v0.1.25}}}"
HARBOR_NAMESPACE="${_OVERRIDE_HARBOR_NAMESPACE:-${VP_HARBOR_NAMESPACE:-harbor}}"
HARBOR_SECRET_NAME="${_OVERRIDE_HARBOR_SECRET_NAME:-${VP_HARBOR_SECRET_NAME:-harbor-auth}}"
HARBOR_SECRET_KEY="${_OVERRIDE_HARBOR_SECRET_KEY:-${VP_HARBOR_SECRET_KEY:-HARBOR_ADMIN_PASSWORD}}"
HARBOR_USERNAME="${_OVERRIDE_HARBOR_USERNAME:-${VP_HARBOR_USERNAME:-admin}}"
GO_BIN_DIR="${_OVERRIDE_GO_BIN_DIR:-${VP_GO_BIN_DIR:-}}"

if [[ -z "$REGISTRY" || -z "$IMAGE_REPO" ]]; then
  echo "ERROR: VP_REGISTRY is not set. Copy ${DIR}/deploy.env.example to ${DIR}/deploy.env and customize it." >&2
  exit 1
fi

IMAGE="${IMAGE_REPO}:${IMAGE_TAG}"

if [[ -n "$GO_BIN_DIR" ]]; then
  export PATH="${GO_BIN_DIR}:$PATH"
fi

echo "==> 1. Running Go tests with race detector..."
(cd "$ROOT_DIR" && go test -race ./...)

echo "==> 2. Building React Web UI..."
(cd "$ROOT_DIR/web" && npm run build)

echo "==> 3. Building static Go binaries (server + multi-platform agents)..."
BUILD_CTX="$(mktemp -d)"
cleanup() {
  rm -rf "$BUILD_CTX"
  kubectl -n "$NAMESPACE" delete pod vibe-planet-kaniko --ignore-not-found >/dev/null 2>&1 || true
  kubectl -n "$NAMESPACE" delete secret kaniko-harbor-auth --ignore-not-found >/dev/null 2>&1 || true
}
trap cleanup EXIT

APP_VERSION="${IMAGE_TAG}"
if [[ "$APP_VERSION" == v[0-9]* ]]; then
  APP_VERSION="${APP_VERSION#v}"
fi
GIT_COMMIT="$(git -C "$ROOT_DIR" rev-parse --short HEAD 2>/dev/null || true)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X github.com/elda27/vibe-planet/internal/version.Version=${APP_VERSION} -X github.com/elda27/vibe-planet/internal/version.Commit=${GIT_COMMIT} -X github.com/elda27/vibe-planet/internal/version.BuildTime=${BUILD_TIME}"

mkdir -p "$BUILD_CTX/agent-binaries"
(cd "$ROOT_DIR" && \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/vibe-planet-server" ./cmd/vibe-planet-server && \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/vibe-planet-cli" ./cmd/vibe-planet-cli && \
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/agent-binaries/vibe-planet-agent-linux-amd64" ./cmd/vibe-planet-agent && \
  CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/agent-binaries/vibe-planet-agent-linux-arm64" ./cmd/vibe-planet-agent && \
  CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/agent-binaries/vibe-planet-agent-darwin-amd64" ./cmd/vibe-planet-agent && \
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -buildvcs=false -trimpath -ldflags "$LDFLAGS" -o "$BUILD_CTX/agent-binaries/vibe-planet-agent-darwin-arm64" ./cmd/vibe-planet-agent)
cp "$BUILD_CTX/agent-binaries/vibe-planet-agent-linux-amd64" "$BUILD_CTX/vibe-planet-agent"

cp -r "$ROOT_DIR/web/dist" "$BUILD_CTX/dist"

cat > "$BUILD_CTX/Dockerfile" <<'EOF'
FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates git bash curl \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY vibe-planet-server /app/vibe-planet-server
COPY vibe-planet-agent /app/vibe-planet-agent
COPY vibe-planet-cli /app/vibe-planet-cli
COPY agent-binaries /app/agent-binaries
COPY dist /app/dist
RUN chmod 0755 /app/vibe-planet-server /app/vibe-planet-agent /app/vibe-planet-cli /app/agent-binaries/*
ENV PATH="/app:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" \
    HOME="/tmp" \
    VP_AGENT_BIN_DIR="/app/agent-binaries"
USER 65532:65532
EXPOSE 8080 8443
ENTRYPOINT ["/app/vibe-planet-server"]
CMD ["-config", "/config/vibe-planet.json"]
EOF

TAR_FILE="$BUILD_CTX/context.tar.gz"
tar -C "$BUILD_CTX" -czf "$TAR_FILE" Dockerfile vibe-planet-server vibe-planet-agent vibe-planet-cli agent-binaries dist

echo "==> 4. Creating temporary registry auth secret for Kaniko..."
kubectl create namespace "$NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
HARBOR_PASS="$(kubectl -n "$HARBOR_NAMESPACE" get secret "$HARBOR_SECRET_NAME" -o "jsonpath={.data.${HARBOR_SECRET_KEY}}" | base64 -d)"
DOCKER_AUTH="$(printf '%s:%s' "$HARBOR_USERNAME" "$HARBOR_PASS" | base64 -w0)"
unset HARBOR_PASS

# Pass registry credentials via stdin instead of --from-literal so they never appear in process arguments.
printf '{"auths":{"%s":{"auth":"%s"}}}' "${REGISTRY}" "${DOCKER_AUTH}" | \
  kubectl -n "$NAMESPACE" create secret generic kaniko-harbor-auth \
    --from-file=config.json=/dev/stdin \
    --dry-run=client -o yaml | kubectl apply -f -
unset DOCKER_AUTH

echo "==> 5. Running ephemeral Kaniko builder pod -> ${IMAGE} ..."
kubectl -n "$NAMESPACE" delete pod vibe-planet-kaniko --ignore-not-found --wait=true

kubectl -n "$NAMESPACE" apply -f - <<EOF
apiVersion: v1
kind: Pod
metadata:
  name: vibe-planet-kaniko
  namespace: ${NAMESPACE}
spec:
  automountServiceAccountToken: false
  restartPolicy: Never
  containers:
    - name: uploader
      image: busybox:1.36
      command: ["sh", "-c", "while [ ! -f /workspace/.ready ]; do sleep 1; done; echo context ready"]
      volumeMounts:
        - name: workspace
          mountPath: /workspace
    - name: kaniko
      image: gcr.io/kaniko-project/executor:v1.23.2-debug
      command:
        - /busybox/sh
        - -c
        - |
          while [ ! -f /workspace/.ready ]; do sleep 1; done
          /kaniko/executor \
            --context=tar:///workspace/context.tar.gz \
            --dockerfile=Dockerfile \
            --destination=${IMAGE} \
            --destination=${IMAGE_REPO}:latest \
            --snapshot-mode=redo \
            --use-new-run
      volumeMounts:
        - name: workspace
          mountPath: /workspace
        - name: docker-config
          mountPath: /kaniko/.docker
          readOnly: true
  volumes:
    - name: workspace
      emptyDir: {}
    - name: docker-config
      secret:
        secretName: kaniko-harbor-auth
EOF

echo "==> Waiting for builder pod to start..."
kubectl -n "$NAMESPACE" wait --for=jsonpath='{.status.phase}'=Running pod/vibe-planet-kaniko --timeout=120s

echo "==> Uploading build context..."
kubectl -n "$NAMESPACE" cp "$TAR_FILE" vibe-planet-kaniko:/workspace/context.tar.gz -c uploader
kubectl -n "$NAMESPACE" exec vibe-planet-kaniko -c uploader -- touch /workspace/.ready

echo "==> Streaming Kaniko build logs..."
kubectl -n "$NAMESPACE" logs -f vibe-planet-kaniko -c kaniko
kubectl -n "$NAMESPACE" wait --for=jsonpath='{.status.phase}'=Succeeded pod/vibe-planet-kaniko --timeout=60s || true

PHASE="$(kubectl -n "$NAMESPACE" get pod vibe-planet-kaniko -o jsonpath='{.status.phase}')"
EXIT_CODE="$(kubectl -n "$NAMESPACE" get pod vibe-planet-kaniko -o jsonpath='{.status.containerStatuses[?(@.name=="kaniko")].state.terminated.exitCode}')"
kubectl -n "$NAMESPACE" delete pod vibe-planet-kaniko --ignore-not-found
kubectl -n "$NAMESPACE" delete secret kaniko-harbor-auth --ignore-not-found

if [[ "$PHASE" != "Succeeded" && "$EXIT_CODE" != "0" ]]; then
  echo "ERROR: Kaniko build failed (phase=$PHASE exit_code=$EXIT_CODE)" >&2
  exit 1
fi

echo "==> Pushed ${IMAGE} and ${IMAGE_REPO}:latest successfully!"
