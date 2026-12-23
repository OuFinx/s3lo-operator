# Releasing

The routine for every version: check, analyse, update, release. Stop at the first step that fails.

## 1. Check

```bash
go vet ./... && go test -race ./...
helm lint deploy/helm/s3lo-operator
make e2e
```

`make e2e` starts a containerd node, a local S3 server and the proxy configured by the chart, all in Docker, then pulls and runs images. CI runs it on every pull request. What it does not cover: scheduling, Pod Identity or IRSA, and a real AWS bucket. Before a minor or major release, install the chart on a test cluster and start one pod from `s3.local/...`.

## 2. Analyse

- **Known vulnerabilities:** `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`
- **Engine version:** the serving code comes from `github.com/OuFinx/s3lo/v3`. A fix there reaches nodes only after it is updated here.
- **Memory:** `make e2e` prints the proxy's peak while pulling a 280 MB image. If it grew, change `resources.limits.memory`.
- **Version number:** a renamed or removed chart value is a major version, a new value or changed default is minor, anything else is a patch.

## 3. Update

```bash
go get github.com/OuFinx/s3lo/v3@vX.Y.Z && go mod tidy
```

This brings the engine's own dependency versions with it. Do not update `github.com/klauspost/compress` separately: the engine needs the exact encoder it was released with.

Set the new version in three places, the release workflow refuses a tag that does not match them: `version` and `appVersion` in `Chart.yaml`, `image.tag` in `values.yaml`. Update `ROADMAP.md`, `GUIDE.md` and `README.md`, open a pull request, and merge it when CI is green.

## 4. Release

Dry run: `goreleaser release --snapshot --clean` builds both architectures and publishes nothing.

```bash
git switch main && git pull --ff-only
git tag vX.Y.Z && git push origin vX.Y.Z
```

The workflow publishes the image first and the chart after it. The first time the chart is published, open the `charts/s3lo-operator` package on GitHub and make it public, new packages are private.

Check the result:

```bash
docker manifest inspect ghcr.io/oufinx/s3lo-operator:X.Y.Z      # lists amd64 and arm64
helm show chart oci://ghcr.io/oufinx/charts/s3lo-operator --version X.Y.Z
IMAGE=ghcr.io/oufinx/s3lo-operator:X.Y.Z make e2e
```

## If a release is bad

Nodes keep running the containers they have, only new pulls are affected. Go back with `helm rollback s3lo-operator -n s3lo`, then fix and release the next patch. Do not reuse a tag: nodes with `IfNotPresent` keep the image they already pulled.
