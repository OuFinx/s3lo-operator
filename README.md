# s3lo-operator

**Run pods straight from an S3 bucket. No registry, no CRDs, no image pull secrets.**

![A containerd node pulling and running an image from S3](docs/assets/demo.gif)

[![CI](https://github.com/OuFinx/s3lo-operator/actions/workflows/ci.yml/badge.svg)](https://github.com/OuFinx/s3lo-operator/actions/workflows/ci.yml)
[![Release](https://github.com/OuFinx/s3lo-operator/actions/workflows/release.yml/badge.svg)](https://github.com/OuFinx/s3lo-operator/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

A DaemonSet that runs a small read-only registry on every node. Push images to a bucket with [s3lo](https://github.com/OuFinx/s3lo), then change one line in the pod:

```yaml
containers:
  - name: myapp
    image: s3.local/my-bucket/myapp:v1.0
```

- **Nothing to patch on the node.** The proxy writes one containerd `hosts.toml` file on start and removes it on stop. containerd is not restarted.
- **Node-local.** The registry listens on `127.0.0.1` only, so it is not reachable from the network.
- **Signature enforcement.** With `signing.enabled=true`, an image without a valid cosign signature is refused.
- **Any S3-compatible storage.** AWS S3, MinIO, RustFS, SeaweedFS, Ceph, Cloudflare R2.
- **amd64 and arm64** nodes.

## Quick Start

### 1. Push an image

```bash
curl -sSL https://raw.githubusercontent.com/OuFinx/s3lo/main/install.sh | sh
s3lo push myapp:v1.0 s3://my-bucket/myapp:v1.0
```

The image has to match the node's architecture. For amd64 nodes, build on Apple Silicon with `docker build --platform linux/amd64`.

### 2. Install the chart

```bash
helm install s3lo-operator oci://ghcr.io/oufinx/charts/s3lo-operator \
  --version 1.6.0 \
  --namespace s3lo \
  --create-namespace
```

Charts up to 1.5.0 were not published separately. Install those from a checkout: `helm install s3lo-operator deploy/helm/s3lo-operator`.

### 3. Give it read access to the bucket

On EKS, associate an IAM role with the `s3lo-proxy` service account through [Pod Identity](https://docs.aws.amazon.com/eks/latest/userguide/pod-identities.html):

```bash
aws eks create-pod-identity-association \
  --cluster-name my-cluster \
  --namespace s3lo \
  --service-account-name s3lo-proxy \
  --role-arn arn:aws:iam::123456789012:role/s3lo-role
```

The role needs this policy:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:GetObject", "s3:ListBucket", "s3:GetBucketLocation"],
      "Resource": ["arn:aws:s3:::my-bucket", "arn:aws:s3:::my-bucket/*"]
    }
  ]
}
```

IRSA, Terraform and multiple buckets are covered in the [guide](GUIDE.md#aws-access-configuration).

<details>
<summary>Not on AWS? Use any S3-compatible service</summary>

Create a Secret with the keys `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, then:

```bash
helm install s3lo-operator oci://ghcr.io/oufinx/charts/s3lo-operator \
  --version 1.6.0 --namespace s3lo --create-namespace \
  --set storage.endpoint=http://minio.storage.svc:9000 \
  --set storage.region=us-east-1 \
  --set storage.credentialsSecret.name=s3-credentials \
  --set dnsPolicy=ClusterFirstWithHostNet
```

`dnsPolicy` is only needed when the endpoint is a Service inside the cluster: the pod uses the host network, and the node cannot resolve Service names on its own.

</details>

## How It Works

```mermaid
flowchart LR
  subgraph node[Kubernetes node]
    kubelet --> containerd
    containerd -- "s3.local, via hosts.toml" --> proxy["s3lo-proxy<br/>127.0.0.1:5732"]
  end
  proxy -- "manifests, chunks" --> s3[(S3 bucket)]
  containerd -- "whole blobs, by presigned URL" --> s3
```

The proxy answers the read half of the OCI Distribution API. Layers that s3lo stored as chunks are assembled by the proxy; a blob stored as one object is a redirect to a presigned S3 URL, so its bytes never pass through the proxy.

The serving code is the [s3lo](https://github.com/OuFinx/s3lo) engine used as a library. This repository adds what is specific to a node: bucket-per-path routing, the containerd setup, the chart and the metrics.

## Requirements

- containerd 1.5+ with `config_path` pointing at a `certs.d` directory. This is the default on EKS. On k3s set `containerd.certsDir=/var/lib/rancher/k3s/agent/etc/containerd/certs.d`.
- Images pushed with [s3lo](https://github.com/OuFinx/s3lo).

## Configuration

| Value | Description | Default |
|-------|-------------|---------|
| `proxy.host` | Address the registry listens on. It has no authentication, keep it on loopback | `127.0.0.1` |
| `proxy.port` | Registry port | `5732` |
| `proxy.presignTTL` | Lifetime of presigned S3 URLs | `1h` |
| `containerd.certsDir` | containerd `certs.d` directory on the host | `/etc/containerd/certs.d` |
| `storage.endpoint` | S3-compatible endpoint, empty for AWS | `""` |
| `storage.region` | Region override | `""` |
| `storage.credentialsSecret.name` | Secret with `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` | `""` |
| `signing.enabled` | Refuse images without a valid cosign signature | `false` |
| `signing.keyRef` | Public key: KMS reference or file path | `""` |
| `signing.keySecret.name` | Secret holding the public key, mounted at `/etc/s3lo/signing` | `""` |
| `cache.ttl` | How long a moved tag can still resolve to the old image | `5m` |
| `cache.dir` | Also keep manifests on disk (empty = memory only) | `""` |
| `cache.maxEntries` | Manifests kept in the cache | `10000` |
| `rateLimit.s3MaxConcurrent` | Concurrent S3 calls per node | `20` |
| `readiness.healthBucket` | Bucket the readiness probe checks (empty = skip) | `""` |
| `metrics.enabled` / `metrics.port` | Prometheus Service and port, `/metrics` | `true` / `9090` |
| `resources.limits.memory` | Memory limit, see [sizing](GUIDE.md#memory) | `512Mi` |
| `dnsPolicy` | Pod DNS policy, see above | `""` |
| `serviceAccount.annotations` | For IRSA | `{}` |
| `nodeSelector`, `tolerations` | Scheduling. Tainted nodes need a toleration to get a proxy | `{}`, `[]` |

## Troubleshooting

| Symptom | Likely cause |
|---------|--------------|
| `docker.io` in the pull error | The reference must start with `s3.local/`, not `s3/` |
| `no such host s3.local` | No proxy on that node, or containerd ignores `certs.d`: check `config_path` |
| `exec format error` | The image was built for another architecture |
| `not found` | Check the bucket, name and tag with `s3lo list s3://my-bucket/` |

The proxy log says what failed: `kubectl logs -n s3lo daemonset/s3lo-operator`. More in the [guide](GUIDE.md#troubleshooting).

## Development

`make test` runs the unit tests. `make e2e` pulls real images through the proxy with a real containerd and a local S3 server, using only Docker: no cluster and no AWS account. See [CONTRIBUTING.md](CONTRIBUTING.md) and [RELEASING.md](RELEASING.md).

## License

[MIT](LICENSE)
