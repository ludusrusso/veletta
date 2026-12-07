#!/usr/bin/env bash
set -euo pipefail
umask 077

assets="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
state="${SATL_HOME:-$HOME/.satl}/platform"
admin="$state/kubeconfig"
owner="$state/node-id"
node=veletta-control-plane
context=kind-veletta
mkdir -p "$state"
chmod 700 "$state"

die() { echo "Veletta platform: $*" >&2; exit 1; }
k() { kubectl --kubeconfig "$admin" --context "$context" "$@"; }
case "$#:${1:-}" in
  0:) projects=(fy kannon redcarbon) ;;
  1:fy|1:kannon|1:redcarbon) projects=("$1") ;;
  *) die "usage: $0 [fy|kannon|redcarbon]" ;;
esac


clusters="$(kind get clusters)"
if ! printf '%s\n' "$clusters" | grep -Fxq veletta; then
  [[ ! -s "$owner" ]] || die "platform state already belongs to another cluster; migrate the existing cluster before setup"
  kind create cluster --name veletta --config "$assets/kind.yaml" --kubeconfig "$admin" --wait 120s
  docker inspect --format '{{.Id}}' "$node" > "$owner"
fi
[[ -s "$owner" && -s "$admin" ]] || die 'existing kind cluster veletta has no ownership record in this SATL_HOME'
[[ "$(docker inspect --format '{{.Id}}' "$node")" == "$(cat "$owner")" ]] ||
  die 'existing kind cluster veletta does not match the recorded control plane'
api="$(k config view --minify -o jsonpath='{.clusters[0].cluster.server}')"
[[ "$api" == "https://$(docker port "$node" 6443/tcp)" ]] ||
  die 'admin kubeconfig endpoint does not match the kind control plane'
k wait --for=condition=Ready node/"$node" --timeout=120s

version=v1.9.1
sha256=72b3971364f172eb0b9636c7142cc84ff695467bc065897958bde85a3c06cfd5
manifest="$state/envoy-gateway-$version.yaml"
matches() { printf '%s  %s\n' "$sha256" "$1" | shasum -a 256 -c --status 2>/dev/null; }
tmp="$(mktemp -d "$state/.setup.XXXXXXXX")"
trap 'rm -rf -- "$tmp"' EXIT
if ! matches "$manifest"; then
  curl -fsSL --retry 3 -o "$tmp/envoy.yaml" \
    "https://github.com/envoyproxy/gateway/releases/download/$version/install.yaml"
  matches "$tmp/envoy.yaml" || die "Envoy Gateway $version manifest checksum mismatch"
  mv -f "$tmp/envoy.yaml" "$manifest"
fi
k apply --server-side --force-conflicts -f "$manifest" >/dev/null
k -n envoy-gateway-system rollout status deploy/envoy-gateway --timeout=5m
# kubectl apply replaces the whole listener list on this Gateway CRD.
# Rebuild fork listeners from the namespaces owned by the platform.
forks="$(k get namespaces -l veletta.local/parent -o 'jsonpath={range .items[*]}{.metadata.name}{" "}{end}')"
awk -v forks="$forks" '
  /^    - name: fy$/ { capture=1 }
  /^    - name: kannon$/ {
    capture=0
    count=split(forks, names, " ")
    for (i=1; i<=count; i++) {
      entry=template
      gsub(/fy/, names[i], entry)
      printf "%s", entry
    }
  }
  capture { template=template $0 "\n" }
  { print }
' "$assets/gateway.yaml" > "$tmp/gateway.yaml"
k apply -f "$tmp/gateway.yaml"

# Kind's kubelet serves a self-signed certificate. Scope the scrape exception
# to the metrics-server deployment on this local cluster.
metrics="$state/metrics-server-v0.9.1.yaml"
metrics_sha=3c7f57cdbee0f57fb0259a150e8f6d6cb4f29d72d1aa5dce8803151dd6d4c2a1
if ! printf '%s  %s\n' "$metrics_sha" "$metrics" | shasum -a 256 -c --status 2>/dev/null; then
  curl -fsSL --retry 3 -o "$tmp/metrics.yaml" \
    https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.9.1/components.yaml
  printf '%s  %s\n' "$metrics_sha" "$tmp/metrics.yaml" | shasum -a 256 -c --status ||
    die "metrics-server manifest checksum mismatch"
  mv -f "$tmp/metrics.yaml" "$metrics"
fi
sed '/^        - --kubelet-use-node-status-port$/a\
        - --kubelet-insecure-tls
' "$metrics" | k apply -f -

ca="$(k config view --minify --flatten --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')"
for project in "${projects[@]}"; do
  namespace="$(k get namespace "$project" --ignore-not-found \
    -o 'jsonpath={.metadata.name}/{.metadata.labels.satl\.local/project}')"
  [[ -z "$namespace" || "$namespace" == "$project/$project" ]] ||
    die "existing namespace $project is not managed by Veletta"
  sed "s/PROJECT/$project/g" "$assets/project.yaml" | k apply -f -
  token=
  for ((attempt=0; attempt<30; attempt++)); do
    token="$(k -n "$project" get secret satl-tilt-token -o jsonpath='{.data.token}')"
    [[ -n "$token" ]] && break
    sleep 1
  done
  [[ -n "$token" ]] || die "service account token for $project was not provisioned"
  token="$(printf '%s' "$token" | base64 -d)"
  cat > "$tmp/$project.kubeconfig" <<CONFIG
apiVersion: v1
kind: Config
clusters:
  - name: $context
    cluster:
      server: $api
      certificate-authority-data: $ca
users:
  - name: satl-tilt-$project
    user:
      token: $token
contexts:
  - name: $context
    context:
      cluster: $context
      namespace: $project
      user: satl-tilt-$project
current-context: $context
CONFIG
  mv -f "$tmp/$project.kubeconfig" "$state/$project.kubeconfig"
done

k -n envoy-gateway-system wait gateway/local-stack --for=condition=Programmed --timeout=5m
