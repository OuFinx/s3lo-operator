#!/usr/bin/env bash
# Pulls real images through the proxy with a real containerd, without a cluster.
#
#   scripts/e2e.sh [helm flags]   # needs docker, helm, yq, cosign and s3lo on PATH
#
# One container plays the node (containerd), another runs the proxy in the node's
# network namespace, and RustFS is the S3 service. The proxy's environment, memory
# limit and security context come out of the rendered chart, so a value the chart
# sets and the binary ignores fails here. IMAGE=<ref> tests a prebuilt image.
set -uo pipefail
cd "$(dirname "$0")/.."

HELM_FLAGS=("$@")
S3LO=${S3LO:-s3lo}
IMAGE=${IMAGE:-}
RUSTFS=${RUSTFS:-rustfs/rustfs:1.1.0}
N=s3loe2e$$
WORK=$(mktemp -d)
FAILED=0
export AWS_ACCESS_KEY_ID=e2e-access AWS_SECRET_ACCESS_KEY=e2e-secret-key AWS_REGION=us-east-1
unset AWS_PROFILE

cleanup() {
  docker rm -fv "$N-proxy" "$N-node" "$N-s3" >/dev/null 2>&1
  docker network rm "$N" >/dev/null 2>&1
  docker volume rm "$N-certs" >/dev/null 2>&1
  docker rmi -f "$N:proxy" "$N:app" "$N:big" >/dev/null 2>&1
  rm -r "$WORK"
}
trap cleanup EXIT
ok() { local n=$1; shift; if "$@" >"$WORK/out" 2>&1; then echo "PASS $n"; else echo "FAIL $n"; tail -3 "$WORK/out" | cut -c1-300 | sed 's/^/     /'; FAILED=$((FAILED + 1)); fi; }
no() { local n=$1; shift; if "$@" >"$WORK/out" 2>&1; then echo "FAIL $n (expected an error)"; FAILED=$((FAILED + 1)); else echo "PASS $n"; fi; }

if [ -z "$IMAGE" ]; then
  IMAGE=$N:proxy
  arch=$(docker version -f '{{.Server.Arch}}')
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$WORK/linux/$arch/s3lo-proxy" ./cmd/s3lo-proxy || exit 1
  cp Dockerfile "$WORK/"
  docker build -q -t "$IMAGE" "$WORK" >/dev/null || exit 1
fi

docker network create "$N" >/dev/null
docker run -d --name "$N-s3" --network "$N" --network-alias s3 -p 127.0.0.1::9000 \
  -e RUSTFS_ACCESS_KEY=$AWS_ACCESS_KEY_ID -e RUSTFS_SECRET_KEY=$AWS_SECRET_ACCESS_KEY "$RUSTFS" /data >/dev/null
docker run -d --name "$N-node" --network "$N" --privileged -v "$N-certs:/etc/containerd/certs.d" \
  --entrypoint sh docker:28-dind -c 'mkdir /sys/fs/cgroup/init && echo $$ >/sys/fs/cgroup/init/cgroup.procs && sed "s/ / +/g;s/^/+/" /sys/fs/cgroup/cgroup.controllers >/sys/fs/cgroup/cgroup.subtree_control; exec containerd' >/dev/null || exit 1
S3=http://$(docker port "$N-s3" 9000 | head -1)

mkdir "$WORK/ctx"
echo hello >"$WORK/ctx/f"
printf 'FROM scratch\nCOPY f /f\n' | docker build -q -t "$N:app" -f - "$WORK/ctx" >/dev/null
# Four layers that do not compress: the worst case for proxy memory.
for i in 1 2 3 4; do head -c 70000000 /dev/urandom >"$WORK/ctx/b$i"; done
printf 'FROM scratch\nCOPY b1 /\nCOPY b2 /\nCOPY b3 /\nCOPY b4 /\n' | docker build -q -t "$N:big" -f - "$WORK/ctx" >/dev/null

for _ in $(seq 60); do curl -s -o /dev/null "$S3" && docker exec "$N-node" ctr version >/dev/null 2>&1 && break; sleep 0.5; done
docker exec "$N-node" ctr version >/dev/null || exit 1
curl -sf -X PUT --aws-sigv4 aws:amz:us-east-1:s3 -u "$AWS_ACCESS_KEY_ID:$AWS_SECRET_ACCESS_KEY" "$S3/images" || echo "bucket creation failed"
ok "push" "$S3LO" push "$N:app" s3://images/team/app:v1 --endpoint "$S3"
ok "push a large image" "$S3LO" push "$N:big" s3://images/big:v1 --endpoint "$S3"
ok "copy a multi-arch image" "$S3LO" copy public.ecr.aws/docker/library/busybox:1.37 s3://images/busybox:1 --endpoint "$S3"
(cd "$WORK" && COSIGN_PASSWORD=x cosign generate-key-pair >/dev/null 2>&1)
ok "sign" env COSIGN_PASSWORD=x "$S3LO" sign s3://images/busybox:1 --key "$WORK/cosign.key" --endpoint "$S3"

proxy() { # helm flags... renders the chart and runs its container
  docker rm -f "$N-proxy" >/dev/null 2>&1
  helm template t deploy/helm/s3lo-operator --set storage.endpoint=http://s3:9000 --set storage.region=us-east-1 ${HELM_FLAGS[@]+"${HELM_FLAGS[@]}"} "$@" >"$WORK/chart.yaml" || return 1
  local c='select(.kind=="DaemonSet")|.spec.template.spec.containers[0]'
  yq -N "$c|.env[]|.name + \"=\" + .value" "$WORK/chart.yaml" >"$WORK/env"
  local mem; mem=$(yq -N "$c|.resources.limits.memory" "$WORK/chart.yaml")
  local cpu; cpu=$(yq -N "$c|.resources.limits.cpu // \"0\"" "$WORK/chart.yaml")
  case $cpu in *m) cpu=$(awk "BEGIN{print ${cpu%m}/1000}") ;; esac
  docker run -d --name "$N-proxy" --cpus "$cpu" --network "container:$N-node" --env-file "$WORK/env" -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY \
    --memory "${mem%i}" --memory-swap "${mem%i}" --read-only --user 0 --cap-drop ALL --security-opt no-new-privileges \
    -v "$N-certs:/host/etc/containerd/certs.d" -v "$WORK/cosign.pub:/etc/s3lo/signing/key.pub:ro" "$IMAGE" >/dev/null
  for _ in $(seq 60); do docker exec "$N-node" wget -qO- http://127.0.0.1:5732/readyz >/dev/null 2>&1 && return 0; sleep 0.25; done
  docker logs "$N-proxy" 2>&1 | tail -5; return 1
}
pull() { docker exec "$N-node" ctr images pull --hosts-dir /etc/containerd/certs.d "$@"; }

ok "proxy starts from the chart's own values" proxy --set readiness.healthBucket=images
[ "$FAILED" = 0 ] || { echo "nothing to test without a proxy"; docker logs "$N-proxy" 2>&1 | tail -3; [ -n "${KEEP_GOING:-}" ] || exit "$FAILED"; }
ok "pull" pull s3.local/images/team/app:v1
ok "pull a multi-arch image" pull s3.local/images/busybox:1
ok "container starts from the pulled image" docker exec "$N-node" ctr run --rm --snapshotter native s3.local/images/busybox:1 t echo started
start=$(date +%s)
ok "pull 280 MB within the memory limit" pull s3.local/images/big:v1
echo "     took $(($(date +%s) - start))s"
[ "$(docker inspect -f '{{.State.OOMKilled}} {{.State.Running}}' "$N-proxy")" = "false true" ] && echo "PASS proxy survived" || { echo "FAIL proxy survived"; FAILED=$((FAILED + 1)); }
echo "     peak memory $(docker exec "$N-s3" true; docker run --rm --privileged --pid=host --cgroupns=host -v /sys/fs/cgroup:/cg:ro public.ecr.aws/docker/library/busybox:1.37 cat "/cg/docker/$(docker inspect -f '{{.Id}}' "$N-proxy")/memory.peak" 2>/dev/null | awk '{printf "%d MB", $1/1e6}')"
no "missing image is an error" pull s3.local/images/nope:v1
ok "metrics count the pulls" sh -c "docker exec $N-node wget -qO- http://127.0.0.1:9090/metrics | grep 's3lo_blob_requests_total{' "
if [ -n "${DEMO:-}" ]; then # record the README GIF against this node
  docker exec "$N-node" ctr images rm s3.local/images/busybox:1 >/dev/null
  NODE=$N-node vhs demo.tape
fi
node_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$N-node")
no "registry is not reachable from outside the node" docker run --rm --network "$N" public.ecr.aws/docker/library/busybox:1.37 wget -T 3 -qO- "http://$node_ip:5732/v2/"

ok "proxy starts with signature enforcement" proxy --set signing.enabled=true --set signing.keyRef=/etc/s3lo/signing/key.pub
ok "signed multi-arch image pulls" pull s3.local/images/busybox:1
no "unsigned image refused" pull s3.local/images/team/app:v1
docker stop "$N-proxy" >/dev/null
no "stopping removes the containerd mapping" docker exec "$N-node" test -e /etc/containerd/certs.d/s3.local/hosts.toml

echo "== $FAILED failed"
exit "$FAILED"
