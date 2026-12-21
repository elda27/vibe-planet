#!/usr/bin/env bash
set -euo pipefail
shopt -u patsub_replacement 2>/dev/null || true

DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${DEPLOY_ENV_FILE:-$DIR/deploy.env}"

# Preserve explicit caller environment overrides over deploy.env
_OVERRIDE_IMAGE="${VIBE_PLANET_IMAGE:-}"
_OVERRIDE_NAMESPACE="${VP_NAMESPACE:-}"
_OVERRIDE_IMAGE_REPO="${VP_IMAGE_REPO:-}"
_OVERRIDE_IMAGE_TAG="${VP_IMAGE_TAG:-}"
_OVERRIDE_IMAGE_DIGEST="${VP_IMAGE_DIGEST:-}"
_OVERRIDE_BASE_URL="${VP_BASE_URL:-}"
_OVERRIDE_MTLS_PUBLIC_URL="${VP_MTLS_PUBLIC_URL:-}"
_OVERRIDE_AGENT_RELAY_URL="${VP_AGENT_RELAY_URL:-}"
_OVERRIDE_TRUST_DOMAIN="${VP_TRUST_DOMAIN:-}"
_OVERRIDE_BOOTSTRAP_USERNAME="${VP_BOOTSTRAP_USERNAME:-}"
_OVERRIDE_BOOTSTRAP_EMAIL="${VP_BOOTSTRAP_EMAIL:-}"
_OVERRIDE_DB_LOCAL_PATH="${VP_DB_LOCAL_PATH:-}"
_OVERRIDE_DB_NODE_HOSTNAME="${VP_DB_NODE_HOSTNAME:-}"

if [[ -f "$ENV_FILE" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
fi

VP_NAMESPACE="${_OVERRIDE_NAMESPACE:-${VP_NAMESPACE:-vibe-planet}}"
VP_IMAGE_REPO="${_OVERRIDE_IMAGE_REPO:-${VP_IMAGE_REPO:-ghcr.io/elda27/vibe-planet}}"
VP_IMAGE_TAG="${_OVERRIDE_IMAGE_TAG:-${VP_IMAGE_TAG:-v0.1.27}}"
VP_IMAGE_DIGEST="${_OVERRIDE_IMAGE_DIGEST:-${VP_IMAGE_DIGEST:-}}"
if [[ -n "${_OVERRIDE_IMAGE}" ]]; then
  VIBE_PLANET_IMAGE="${_OVERRIDE_IMAGE}"
elif [[ -z "${VIBE_PLANET_IMAGE:-}" ]]; then
  if [[ -n "${VP_IMAGE_DIGEST}" ]]; then
    VIBE_PLANET_IMAGE="${VP_IMAGE_REPO}:${VP_IMAGE_TAG}@${VP_IMAGE_DIGEST}"
  else
    VIBE_PLANET_IMAGE="${VP_IMAGE_REPO}:${VP_IMAGE_TAG}"
  fi
fi
VP_BASE_URL="${_OVERRIDE_BASE_URL:-${VP_BASE_URL:-}}"
VP_MTLS_PUBLIC_URL="${_OVERRIDE_MTLS_PUBLIC_URL:-${VP_MTLS_PUBLIC_URL:-}}"
VP_AGENT_RELAY_URL="${_OVERRIDE_AGENT_RELAY_URL:-${VP_AGENT_RELAY_URL:-}}"
VP_TRUST_DOMAIN="${_OVERRIDE_TRUST_DOMAIN:-${VP_TRUST_DOMAIN:-}}"
VP_BOOTSTRAP_USERNAME="${_OVERRIDE_BOOTSTRAP_USERNAME:-${VP_BOOTSTRAP_USERNAME:-admin}}"
VP_BOOTSTRAP_EMAIL="${_OVERRIDE_BOOTSTRAP_EMAIL:-${VP_BOOTSTRAP_EMAIL:-}}"
VP_DB_LOCAL_PATH="${_OVERRIDE_DB_LOCAL_PATH:-${VP_DB_LOCAL_PATH:-}}"
VP_DB_NODE_HOSTNAME="${_OVERRIDE_DB_NODE_HOSTNAME:-${VP_DB_NODE_HOSTNAME:-}}"

require_var() {
  local name="$1"
  local val="${!name:-}"
  if [[ -z "$val" ]]; then
    echo "ERROR: ${name} is not set. Copy ${DIR}/deploy.env.example to ${DIR}/deploy.env and customize it (or pass ${name} via environment)." >&2
    exit 1
  fi
}

require_var VIBE_PLANET_IMAGE
require_var VP_BASE_URL
require_var VP_MTLS_PUBLIC_URL
require_var VP_BOOTSTRAP_EMAIL
require_var VP_DB_LOCAL_PATH
require_var VP_DB_NODE_HOSTNAME

url_host() {
  local u="$1"
  u="${u#*://}"
  u="${u%%/*}"
  u="${u%%:*}"
  printf '%s' "$u"
}

VP_BASE_HOST="$(url_host "$VP_BASE_URL")"
VP_MTLS_HOST="$(url_host "$VP_MTLS_PUBLIC_URL")"
if [[ -n "$VP_AGENT_RELAY_URL" ]]; then
  VP_RELAY_HOST="$(url_host "$VP_AGENT_RELAY_URL")"
else
  VP_RELAY_HOST="$VP_MTLS_HOST"
fi
if [[ -z "$VP_TRUST_DOMAIN" ]]; then
  VP_TRUST_DOMAIN="$VP_BASE_HOST"
fi

render_manifest() {
  local file="$1"
  local content
  content="$(<"$file")"
  content="${content//__VP_NAMESPACE__/$VP_NAMESPACE}"
  content="${content//__VIBE_PLANET_IMAGE__/$VIBE_PLANET_IMAGE}"
  content="${content//__VP_BASE_URL__/$VP_BASE_URL}"
  content="${content//__VP_MTLS_PUBLIC_URL__/$VP_MTLS_PUBLIC_URL}"
  content="${content//__VP_AGENT_RELAY_URL__/$VP_AGENT_RELAY_URL}"
  content="${content//__VP_BASE_HOST__/$VP_BASE_HOST}"
  content="${content//__VP_MTLS_HOST__/$VP_MTLS_HOST}"
  content="${content//__VP_RELAY_HOST__/$VP_RELAY_HOST}"
  content="${content//__VP_TRUST_DOMAIN__/$VP_TRUST_DOMAIN}"
  content="${content//__VP_BOOTSTRAP_USERNAME__/$VP_BOOTSTRAP_USERNAME}"
  content="${content//__VP_BOOTSTRAP_EMAIL__/$VP_BOOTSTRAP_EMAIL}"
  content="${content//__VP_DB_LOCAL_PATH__/$VP_DB_LOCAL_PATH}"
  content="${content//__VP_DB_NODE_HOSTNAME__/$VP_DB_NODE_HOSTNAME}"
  printf '%s\n' "$content"
}

if [[ "${1:-}" == "--render" ]]; then
  render_manifest "$DIR/storage.yaml"
  printf -- '---\n'
  render_manifest "$DIR/database.yaml"
  printf -- '---\n'
  render_manifest "$DIR/server.yaml"
  printf -- '---\n'
  render_manifest "$DIR/mtls-ingress.yaml"
  printf -- '---\n'
  render_manifest "$DIR/tunnel.yaml"
  exit 0
fi

NS="$VP_NAMESPACE"

echo "==> Applying namespace and storage..."
render_manifest "$DIR/storage.yaml" | kubectl apply -f -

echo "==> Ensuring bootstrap secrets exist..."
if ! kubectl -n "$NS" get secret vibe-planet-admin >/dev/null 2>&1; then
  openssl rand -hex 20 | tr -d '\n' | kubectl -n "$NS" create secret generic vibe-planet-admin --from-file=password=/dev/stdin
fi
if ! kubectl -n "$NS" get secret vibe-planet-secrets >/dev/null 2>&1; then
  MASTER_KEY="$(openssl rand -hex 32)"
  kubectl -n "$NS" create secret generic vibe-planet-secrets --from-literal=master_key="$MASTER_KEY"
  unset MASTER_KEY
fi

echo "==> Applying CloudNativePG PostgreSQL cluster..."
render_manifest "$DIR/database.yaml" | kubectl apply -f -
kubectl -n "$NS" wait --for=condition=Ready cluster.postgresql.cnpg.io/vibe-planet-db --timeout=5m

echo "==> Deploying vibe-planet server (${VIBE_PLANET_IMAGE})..."
render_manifest "$DIR/server.yaml" | kubectl apply -f -
render_manifest "$DIR/mtls-ingress.yaml" | kubectl apply -f -
kubectl -n "$NS" rollout status deployment/vibe-planet --timeout=3m

if kubectl -n "$NS" get secret vibe-planet-tunnel >/dev/null 2>&1; then
  echo "==> Deploying Cloudflare Tunnel..."
  render_manifest "$DIR/tunnel.yaml" | kubectl apply -f -
  kubectl -n "$NS" rollout status deployment/vibe-planet-tunnel --timeout=2m
fi

echo "==> Deployment complete!"
kubectl -n "$NS" get pods,svc,ingressroutetcp
