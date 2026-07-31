package proxy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OuFinx/s3lo/v3/pkg/storage"
	"github.com/klauspost/compress/zstd"
	"github.com/prometheus/client_golang/prometheus"
)

// The OCI protocol itself is covered in github.com/OuFinx/s3lo/v3/pkg/serve. What
// is worth testing here is the wiring: that this package's configuration reaches
// the engine and that the daemon addresses buckets the way pods reference them.

func writeObject(t *testing.T, root, bucket, key string, data []byte) {
	t.Helper()
	path := filepath.Join(root, bucket, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

const testManifest = `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"sha256:aa"},"layers":[]}`

func newTestProxy(t *testing.T, cfg ServerConfig) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()

	// The local backend takes the bucket as a directory path, so bucket names in
	// requests are directories under root.
	oldCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldCwd) })

	cfg.Port = "0"
	srv := NewServer(storage.NewLocalClient(), cfg)
	ts := httptest.NewServer(srv.Handler)
	t.Cleanup(ts.Close)
	return ts, root
}

// TestProxyResolvesBucketFromPath is the addressing contract for the DaemonSet:
// a pod referencing <proxy>/<bucket>/<image>:<tag> must reach that bucket.
func TestProxyResolvesBucketFromPath(t *testing.T) {
	ts, root := newTestProxy(t, ServerConfig{PresignTTL: time.Hour})
	writeObject(t, root, "team-a", "manifests/myapp/v1/manifest.json", []byte(testManifest))
	writeObject(t, root, "team-b", "manifests/myapp/v1/manifest.json", []byte(testManifest))

	for _, bucket := range []string{"team-a", "team-b"} {
		resp, err := http.Get(ts.URL + "/v2/" + bucket + "/myapp/manifests/v1")
		if err != nil {
			t.Fatalf("GET %s: %v", bucket, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d (%s)", bucket, resp.StatusCode, body)
		}
		if string(body) != testManifest {
			t.Errorf("%s: wrong manifest served", bucket)
		}
	}
}

// TestProxyServesChunkedLayer is the reason this package had to be rewritten: a
// chunked layer exists only as a recipe plus chunks, so the old presign-redirect
// proxy could never serve one.
func TestProxyServesChunkedLayer(t *testing.T) {
	ts, root := newTestProxy(t, ServerConfig{PresignTTL: time.Hour})

	payload := []byte(strings.Repeat("layer-bytes-", 1024))
	sum := sha256.Sum256(payload)
	layerDigest := hex.EncodeToString(sum[:])

	chunkSum := sha256.Sum256(payload)
	chunkDigest := hex.EncodeToString(chunkSum[:])

	// A single-chunk recipe is enough to exercise the assembly path.
	// The manifest references the compressed digest, so the recipe carries both
	// identities and is stored under the compressed one.
	stored := zstdEncode(t, payload)
	cSum := sha256.Sum256(stored)
	compressedDigest := hex.EncodeToString(cSum[:])
	recipe := map[string]any{
		"layer":            layerDigest,
		"size":             len(payload),
		"compressedDigest": compressedDigest,
		"compressedSize":   len(stored),
		"chunks": []map[string]any{{
			"digest": chunkDigest, "size": len(payload), "compressedSize": len(stored),
		}},
	}
	recipeJSON, err := json.Marshal(recipe)
	if err != nil {
		t.Fatal(err)
	}
	writeObject(t, root, "bkt", "recipes/sha256/"+compressedDigest, recipeJSON)
	writeObject(t, root, "bkt", "chunks/sha256/"+chunkDigest, stored)

	resp, err := http.Get(ts.URL + "/v2/bkt/myapp/blobs/sha256:" + compressedDigest)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status %d (%s)", resp.StatusCode, body)
	}
	// The response is the stored chunks verbatim: a zstd stream the client decodes.
	got, _ := io.ReadAll(resp.Body)
	if sum := sha256.Sum256(got); hex.EncodeToString(sum[:]) != compressedDigest {
		t.Fatal("served stream does not hash to the digest the manifest advertises")
	}
	dec, err := zstd.NewReader(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	raw, err := dec.DecodeAll(got, nil)
	if err != nil {
		t.Fatalf("decode served stream: %v", err)
	}
	if string(raw) != string(payload) {
		t.Fatalf("assembled layer differs: got %d bytes, want %d", len(raw), len(payload))
	}
}

// TestProxyMetricsAreRecorded checks that Metrics is actually reaching the engine
// as an Observer, which a nil-interface mistake would silently break.
func TestProxyMetricsAreRecorded(t *testing.T) {
	reg := prometheus.NewRegistry()
	metrics := NewMetrics(reg)
	ts, root := newTestProxy(t, ServerConfig{PresignTTL: time.Hour, Metrics: metrics})
	writeObject(t, root, "bkt", "manifests/myapp/v1/manifest.json", []byte(testManifest))

	resp, err := http.Get(ts.URL + "/v2/bkt/myapp/manifests/v1")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()

	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	var total float64
	for _, f := range families {
		if f.GetName() == "s3lo_manifest_requests_total" {
			for _, m := range f.GetMetric() {
				total += m.GetCounter().GetValue()
			}
		}
	}
	if total == 0 {
		t.Fatal("engine served a manifest but no metric was recorded")
	}
}

// TestProxyWithoutMetricsDoesNotPanic guards the typed-nil trap: a (*Metrics)(nil)
// stored directly into an interface field would be non-nil and panic on use.
func TestProxyWithoutMetricsDoesNotPanic(t *testing.T) {
	ts, root := newTestProxy(t, ServerConfig{PresignTTL: time.Hour, Metrics: nil})
	writeObject(t, root, "bkt", "manifests/myapp/v1/manifest.json", []byte(testManifest))

	resp, err := http.Get(ts.URL + "/v2/bkt/myapp/manifests/v1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestProxyHealthEndpoints(t *testing.T) {
	ts, _ := newTestProxy(t, ServerConfig{})
	for _, path := range []string{"/healthz", "/readyz"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d", path, resp.StatusCode)
		}
	}
}

func TestNewMetricsServerExposesMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := NewMetrics(reg)
	// A CounterVec with no observed label values is not exported at all, so the
	// endpoint has nothing to show until something is actually counted.
	m.ManifestServed("storage")
	srv := NewMetricsServer("0", reg)
	ts := httptest.NewServer(srv.Handler)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "s3lo_manifest_requests_total") {
		t.Errorf("metrics endpoint did not expose proxy counters:\n%s", firstLines(string(body), 5))
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return fmt.Sprint(strings.Join(lines, "\n"))
}

// zstdEncode compresses a chunk the way chunkstore stores it.
func zstdEncode(t *testing.T, data []byte) []byte {
	t.Helper()
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	return enc.EncodeAll(data, nil)
}
