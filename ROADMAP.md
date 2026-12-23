# s3lo-operator Roadmap

## v1.1.0 - Global Layer Deduplication ✓

- [x] Resolve blobs from global bucket-level path (`bucket/blobs/sha256/`)
- [x] Fallback to v1.0.0 layout for backward compatibility
- [x] Meaningful OCI error messages for missing images

## v1.2.0 - Multi-Architecture Images ✓

- [x] Serve OCI Image Index for multi-arch images
- [x] Handle Accept header for manifest content negotiation

## v1.3.0 - Pull-Through Cache + Observability + Distribution ✓

- [x] Local disk cache for manifests
- [x] FIFO eviction for manifest cache
- [x] Cache hit/miss/error metrics
- [x] Prometheus metrics endpoint (`/metrics` on port 9090)
- [x] Rate limiting for S3 requests (`S3LO_S3_MAX_CONCURRENT`)
- [x] Readiness probe checks S3 connectivity (`S3LO_HEALTH_BUCKET`)
- [x] Support non-EKS Kubernetes clusters (GKE, AKS, k3s, Minio, Ceph)
- [x] Update Helm chart for all new features
- [x] Publish Helm chart to GHCR as OCI artifact
- [x] Verify cosign image signatures before serving

## v1.4.0 - Hardening ✓

- [x] Address the pre-release audit findings in the proxy
- [x] Stricter request validation on the OCI endpoints

## v1.4.1 - Fixes ✓

- [x] Wire the disk-cache volume so it is actually usable
- [x] Return 404, not 500, for a bucket that does not exist

## v1.5.0 - Consume the s3lo Serve Engine ✓

- [x] Replace the duplicated OCI serving code with `s3lo/v3/pkg/serve`
- [x] Follow the engine's move to serving chunks compressed
- [x] Depend on a tagged engine release rather than a commit pseudo-version

## v1.6.0 - Audit Fixes

- [x] `storage.endpoint` reaches the proxy, so S3-compatible storage works from the chart
- [x] The registry listens on loopback only
- [x] Chart published to `oci://ghcr.io/oufinx/charts`, no longer overwriting the image
- [x] arm64 image
- [x] Memory limit that survives a large chunked image
- [x] A moved tag is picked up within 5 minutes instead of 24 hours
- [x] s3lo v3.1.0 engine: signature enforcement tied to the signed tag
- [x] End-to-end test with a real containerd, no cluster needed
