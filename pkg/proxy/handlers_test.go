package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)


// fakeStorage is an in-memory storageClient for tests.
type fakeStorage struct {
	objects    map[string][]byte
	presignURL string
	presignErr error
}

func newFakeStorage() *fakeStorage {
	return &fakeStorage{objects: make(map[string][]byte)}
}

func (f *fakeStorage) put(bucket, key string, data []byte) {
	f.objects[bucket+"/"+key] = data
}

func (f *fakeStorage) GetObject(_ context.Context, bucket, key string) ([]byte, error) {
	data, ok := f.objects[bucket+"/"+key]
	if !ok {
		return nil, fmt.Errorf("object not found: %s/%s", bucket, key)
	}
	return data, nil
}

func (f *fakeStorage) HeadObjectExists(_ context.Context, bucket, key string) (bool, error) {
	_, ok := f.objects[bucket+"/"+key]
	return ok, nil
}

func (f *fakeStorage) PresignGetObject(_ context.Context, _, _ string, _ time.Duration) (string, error) {
	if f.presignErr != nil {
		return "", f.presignErr
	}
	if f.presignURL != "" {
		return f.presignURL, nil
	}
	return "https://s3.example.com/presigned-url", nil
}

// singleManifestJSON is a minimal OCI single-arch manifest.
var singleManifestJSON = []byte(`{"mediaType":"application/vnd.oci.image.manifest.v1+json","schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:abc","size":1},"layers":[]}`)

// imageIndexJSON is a minimal OCI Image Index.
var imageIndexJSON = []byte(`{"mediaType":"application/vnd.oci.image.index.v1+json","schemaVersion":2,"manifests":[]}`)

// noMediaTypeManifestJSON has no mediaType field — should default to single-manifest type.
var noMediaTypeManifestJSON = []byte(`{"schemaVersion":2,"config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"sha256:abc","size":1},"layers":[]}`)

func TestHandleV2_ReturnsOK(t *testing.T) {
	h := &Handlers{cache: NewDigestCache()}
	req := httptest.NewRequest("GET", "/v2/", nil)
	rec := httptest.NewRecorder()
	h.HandleV2(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestHandleManifest_SingleArch_V110(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	ct := rec.Header().Get("Content-Type")
	if ct != "application/vnd.oci.image.manifest.v1+json" {
		t.Errorf("Content-Type = %q, want single-manifest type", ct)
	}
	if rec.Header().Get("Docker-Content-Digest") == "" {
		t.Error("Docker-Content-Digest header must be set")
	}
}

func TestHandleManifest_ImageIndex(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", imageIndexJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	ct := rec.Header().Get("Content-Type")
	if ct != "application/vnd.oci.image.index.v1+json" {
		t.Errorf("Content-Type = %q, want image index type", ct)
	}
}

func TestHandleManifest_HEAD_NoBody(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("HEAD", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD response must have empty body, got %d bytes", rec.Body.Len())
	}
	if rec.Header().Get("Docker-Content-Digest") == "" {
		t.Error("Docker-Content-Digest must be set on HEAD")
	}
}

func TestHandleManifest_NoMediaType_DefaultsToSingleManifest(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", noMediaTypeManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	ct := rec.Header().Get("Content-Type")
	if ct != "application/vnd.oci.image.manifest.v1+json" {
		t.Errorf("Content-Type = %q, want single-manifest type", ct)
	}
}

func TestHandleManifest_V110Fallback_NotFound(t *testing.T) {
	s := newFakeStorage()
	// Neither v1.1.0 nor v1.0.0 path exists
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "MANIFEST_UNKNOWN") {
		t.Errorf("expected MANIFEST_UNKNOWN in body, got: %s", body)
	}
}

func TestHandleManifest_DigestFromCache(t *testing.T) {
	h := NewHandlers(newFakeStorage(), time.Hour)
	h.cache.PutManifest("sha256:cafebabe", singleManifestJSON)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/sha256:cafebabe", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestHandleManifest_DigestFromBlobFallback(t *testing.T) {
	// Index child manifest stored at blobs/sha256/<encoded> by s3lo v1.3.0+.
	// The blob key must be the real digest of its content — the handler verifies
	// that the served bytes hash to the requested digest.
	s := newFakeStorage()
	encoded := fmt.Sprintf("%x", sha256.Sum256(singleManifestJSON))
	s.put("my-bucket", "blobs/sha256/"+encoded, singleManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/sha256:"+encoded, nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

// noSuchBucketStorage returns an S3 NoSuchBucket error from every GetObject.
type noSuchBucketStorage struct{ fakeStorage }

func (s *noSuchBucketStorage) GetObject(_ context.Context, _, _ string) ([]byte, error) {
	return nil, fmt.Errorf("operation error S3: GetObject, NoSuchBucket: The specified bucket does not exist")
}

func TestHandleManifest_NoSuchBucketReturns404(t *testing.T) {
	h := NewHandlers(&noSuchBucketStorage{*newFakeStorage()}, time.Hour)

	// Tag path.
	recTag := httptest.NewRecorder()
	h.HandleManifest(recTag, httptest.NewRequest("GET", "/v2/missing-bucket/app/manifests/v1.0", nil))
	if recTag.Code != http.StatusNotFound {
		t.Fatalf("tag path: status = %d, want 404 for missing bucket", recTag.Code)
	}
	// Digest path.
	recDig := httptest.NewRecorder()
	h.HandleManifest(recDig, httptest.NewRequest("GET", "/v2/missing-bucket/app/manifests/sha256:"+strings.Repeat("a", 64), nil))
	if recDig.Code != http.StatusNotFound {
		t.Fatalf("digest path: status = %d, want 404 for missing bucket", recDig.Code)
	}
}

func TestHandleManifest_DigestMismatchRejected(t *testing.T) {
	// A blob whose content does not hash to the requested digest must be rejected,
	// not served — the proxy must not hand containerd mismatched content.
	s := newFakeStorage()
	s.put("my-bucket", "blobs/sha256/"+strings.Repeat("a", 64), singleManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/sha256:"+strings.Repeat("a", 64), nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (digest mismatch)", rec.Code, http.StatusNotFound)
	}
}

func TestHandleManifest_DigestNotInCache(t *testing.T) {
	// Neither cache nor blobs/ path has the manifest
	h := NewHandlers(newFakeStorage(), time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/sha256:abc123", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if !strings.Contains(rec.Body.String(), "MANIFEST_UNKNOWN") {
		t.Errorf("expected MANIFEST_UNKNOWN in body")
	}
}

func TestHandleBlob_GET_PresignRedirect(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "blobs/sha256/abc123", []byte("layer data"))
	s.presignURL = "https://s3.example.com/presigned"
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/blobs/sha256:abc123", nil)
	rec := httptest.NewRecorder()
	h.HandleBlob(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307 (Temporary Redirect)", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "https://s3.example.com/presigned" {
		t.Errorf("Location = %q, want presigned URL", loc)
	}
}

func TestHandleBlob_HEAD_NoBody(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "blobs/sha256/abc123", []byte("layer data"))
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("HEAD", "/v2/my-bucket/myapp/blobs/sha256:abc123", nil)
	rec := httptest.NewRecorder()
	h.HandleBlob(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD must return empty body, got %d bytes", rec.Body.Len())
	}
	if rec.Header().Get("Docker-Content-Digest") != "sha256:abc123" {
		t.Errorf("Docker-Content-Digest = %q, want sha256:abc123", rec.Header().Get("Docker-Content-Digest"))
	}
}

func TestHandleBlob_NotFound(t *testing.T) {
	h := NewHandlers(newFakeStorage(), time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/blobs/sha256:missing", nil)
	rec := httptest.NewRecorder()
	h.HandleBlob(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if !strings.Contains(rec.Body.String(), "BLOB_UNKNOWN") {
		t.Errorf("expected BLOB_UNKNOWN in body")
	}
}

func TestHandleBlob_V100FallbackFromCache(t *testing.T) {
	s := newFakeStorage()
	// blob only at legacy v1.0.0 per-tag path
	s.put("my-bucket", "myapp/v1.0/blobs/sha256/abc123", []byte("layer data"))
	s.presignURL = "https://s3.example.com/legacy"
	h := NewHandlers(s, time.Hour)
	h.cache.Put("sha256:abc123", "my-bucket", "myapp/v1.0/blobs/sha256/abc123")

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/blobs/sha256:abc123", nil)
	rec := httptest.NewRecorder()
	h.HandleBlob(rec, req)

	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want 307 (Temporary Redirect)", rec.Code)
	}
}

func TestParseManifestPath(t *testing.T) {
	tests := []struct {
		path       string
		wantBucket string
		wantImage  string
		wantRef    string
		wantErr    bool
	}{
		{"/v2/my-bucket/myapp/manifests/v1.0", "my-bucket", "myapp", "v1.0", false},
		{"/v2/my-bucket/org/myapp/manifests/latest", "my-bucket", "org/myapp", "latest", false},
		{"/v2/manifests/v1.0", "", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			bucket, image, ref, err := parseManifestPath(tt.path)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if bucket != tt.wantBucket {
				t.Errorf("bucket = %q, want %q", bucket, tt.wantBucket)
			}
			if image != tt.wantImage {
				t.Errorf("image = %q, want %q", image, tt.wantImage)
			}
			if ref != tt.wantRef {
				t.Errorf("ref = %q, want %q", ref, tt.wantRef)
			}
		})
	}
}

func TestParseBlobPath(t *testing.T) {
	tests := []struct {
		path       string
		wantBucket string
		wantDigest string
		wantErr    bool
	}{
		{"/v2/my-bucket/myapp/blobs/sha256:abc123", "my-bucket", "sha256:abc123", false},
		{"/v2/blobs/sha256:abc", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			bucket, digest, err := parseBlobPath(tt.path)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if bucket != tt.wantBucket {
				t.Errorf("bucket = %q, want %q", bucket, tt.wantBucket)
			}
			if digest != tt.wantDigest {
				t.Errorf("digest = %q, want %q", digest, tt.wantDigest)
			}
		})
	}
}

func TestWriteOCIError(t *testing.T) {
	rec := httptest.NewRecorder()
	writeOCIError(rec, http.StatusNotFound, "MANIFEST_UNKNOWN", "image not found", "detail here")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body map[string][]map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	errs := body["errors"]
	if len(errs) != 1 {
		t.Fatalf("expected 1 error, got %d", len(errs))
	}
	if errs[0]["code"] != "MANIFEST_UNKNOWN" {
		t.Errorf("code = %q, want MANIFEST_UNKNOWN", errs[0]["code"])
	}
}

func TestMediaTypeFromManifest(t *testing.T) {
	tests := []struct {
		data []byte
		want string
	}{
		{singleManifestJSON, "application/vnd.oci.image.manifest.v1+json"},
		{imageIndexJSON, "application/vnd.oci.image.index.v1+json"},
		{noMediaTypeManifestJSON, "application/vnd.oci.image.manifest.v1+json"},
		{[]byte(`{}`), "application/vnd.oci.image.manifest.v1+json"},
	}
	for _, tt := range tests {
		got := mediaTypeFromManifest(tt.data)
		if got != tt.want {
			t.Errorf("mediaTypeFromManifest(%s) = %q, want %q", tt.data, got, tt.want)
		}
	}
}

func TestHandleManifest_VerificationEnabled_Valid(t *testing.T) {
	priv, pub := makeTestKey(t)
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)

	v := makeVerifier(t, pub)
	putSignature(t, s, v, priv, "my-bucket", "myapp", "v1.0", singleManifestJSON)

	h := NewHandlers(s, time.Hour)
	h.verifier = v

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
}

func TestHandleManifest_VerificationEnabled_Unsigned(t *testing.T) {
	_, pub := makeTestKey(t)
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)

	h := NewHandlers(s, time.Hour)
	h.verifier = makeVerifier(t, pub)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d (unsigned image must be rejected)", rec.Code, http.StatusForbidden)
	}
	if !strings.Contains(rec.Body.String(), "DENIED") {
		t.Errorf("expected DENIED in body, got: %s", rec.Body.String())
	}
}

func TestHandleManifest_VerificationEnabled_UnverifiedDigestDenied(t *testing.T) {
	// A direct digest pull that was never verified via its tag must be denied,
	// not served — otherwise signature enforcement is bypassable by pulling by digest.
	_, pub := makeTestKey(t)
	s := newFakeStorage()
	digest := manifestDigest(singleManifestJSON)
	encoded := strings.TrimPrefix(digest, "sha256:")
	s.put("my-bucket", "blobs/sha256/"+encoded, singleManifestJSON)

	h := NewHandlers(s, time.Hour)
	h.verifier = makeVerifier(t, pub) // verifier set, no signature, no prior tag verification

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/"+digest, nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; unverified digest pull must be denied", rec.Code, http.StatusForbidden)
	}
}

func TestHandleManifest_VerificationEnabled_VerifiedTagThenDigest(t *testing.T) {
	// The normal containerd flow: resolve a signed tag (verified), then pull the
	// same manifest by digest. The digest pull must succeed once its tag verified.
	priv, pub := makeTestKey(t)
	s := newFakeStorage()
	digest := manifestDigest(singleManifestJSON)
	encoded := strings.TrimPrefix(digest, "sha256:")
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)
	s.put("my-bucket", "blobs/sha256/"+encoded, singleManifestJSON)

	v := makeVerifier(t, pub)
	putSignature(t, s, v, priv, "my-bucket", "myapp", "v1.0", singleManifestJSON)

	h := NewHandlers(s, time.Hour)
	h.verifier = v

	// 1) Tag pull verifies and caches the manifest.
	recTag := httptest.NewRecorder()
	h.HandleManifest(recTag, httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil))
	if recTag.Code != http.StatusOK {
		t.Fatalf("tag pull status = %d, want 200", recTag.Code)
	}

	// 2) Digest pull of the same (now verified) manifest succeeds.
	recDig := httptest.NewRecorder()
	h.HandleManifest(recDig, httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/"+digest, nil))
	if recDig.Code != http.StatusOK {
		t.Fatalf("verified digest pull status = %d, want 200", recDig.Code)
	}
}

func TestHandleManifest_AcceptHeader_Matching(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json, */*")
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for matching Accept", rec.Code)
	}
}

func TestHandleManifest_AcceptHeader_WildcardAccepted(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", imageIndexJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	req.Header.Set("Accept", "*/*")
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for wildcard Accept", rec.Code)
	}
}

func TestHandleManifest_AcceptHeader_NotAcceptable(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", imageIndexJSON)
	h := NewHandlers(s, time.Hour)

	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	// Client only accepts single-arch manifests, but we have an index.
	req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json")
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusNotAcceptable {
		t.Errorf("status = %d, want 406 for mismatched Accept", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "UNSUPPORTED") {
		t.Errorf("expected UNSUPPORTED in body, got: %s", rec.Body.String())
	}
}

func TestHandleManifest_AcceptHeader_Absent_AlwaysServed(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", imageIndexJSON)
	h := NewHandlers(s, time.Hour)

	// No Accept header — must serve regardless of media type.
	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 when no Accept header", rec.Code)
	}
}

func TestSemaphore_AcquireRelease(t *testing.T) {
	s := newSemaphore(1)
	ctx := context.Background()

	if err := s.acquire(ctx); err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}

	cancelCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.acquire(cancelCtx) }()

	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected context cancellation error on blocked acquire")
	}

	s.release()
}

func TestSemaphore_Nil_NoOp(t *testing.T) {
	s := newSemaphore(0) // 0 → nil semaphore
	ctx := context.Background()
	if err := s.acquire(ctx); err != nil {
		t.Fatalf("nil semaphore acquire must be no-op: %v", err)
	}
	s.release() // must not panic
}

func TestHandleManifest_RateLimitExceeded(t *testing.T) {
	s := newFakeStorage()
	s.put("my-bucket", "manifests/myapp/v1.0/manifest.json", singleManifestJSON)
	h := NewHandlers(s, time.Hour)
	h.sem = newSemaphore(1)

	// Fill the semaphore.
	if err := h.sem.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer h.sem.release()

	// Handler should fail immediately because context is already cancelled.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before the request
	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/v1.0", nil)
	req = req.WithContext(cancelCtx)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 when semaphore full", rec.Code)
	}
}

func TestHandleManifest_DigestRateLimitExceeded(t *testing.T) {
	s := newFakeStorage()
	// No file set — any S3 call would fail anyway; rate limit fires first.
	h := NewHandlers(s, time.Hour)
	h.sem = newSemaphore(1)

	// Fill the semaphore.
	if err := h.sem.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer h.sem.release()

	// Digest ref that is not in cache — must reach semaphore acquire before GetObject.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/v2/my-bucket/myapp/manifests/sha256:deadbeef", nil)
	req = req.WithContext(cancelCtx)
	rec := httptest.NewRecorder()
	h.HandleManifest(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 for digest ref when semaphore full", rec.Code)
	}
}

// failStorage is a storageClient that always returns errors.
type failStorage struct{}

func (f *failStorage) GetObject(_ context.Context, _, _ string) ([]byte, error) {
	return nil, fmt.Errorf("storage unavailable")
}
func (f *failStorage) HeadObjectExists(_ context.Context, _, _ string) (bool, error) {
	return false, fmt.Errorf("storage unavailable")
}
func (f *failStorage) PresignGetObject(_ context.Context, _, _ string, _ time.Duration) (string, error) {
	return "", fmt.Errorf("storage unavailable")
}

// blockingStorage blocks until context is cancelled.
type blockingStorage struct{}

func (b *blockingStorage) GetObject(ctx context.Context, _, _ string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
func (b *blockingStorage) HeadObjectExists(ctx context.Context, _, _ string) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}
func (b *blockingStorage) PresignGetObject(ctx context.Context, _, _ string, _ time.Duration) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestHandleReadyz_HealthBucket_S3Timeout(t *testing.T) {
	h := NewHandlers(&blockingStorage{}, time.Hour)
	h.healthBucket = "my-bucket"
	// Use a cancelled context so the test is instantaneous.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/readyz", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	h.HandleReadyz(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 on S3 timeout/cancel", rec.Code)
	}
}

func TestHandleReadyz_NoHealthBucket_ReturnsOK(t *testing.T) {
	h := NewHandlers(newFakeStorage(), time.Hour)
	// healthBucket is empty — no S3 check.
	req := httptest.NewRequest("GET", "/readyz", nil)
	rec := httptest.NewRecorder()
	h.HandleReadyz(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleReadyz_HealthBucket_S3Reachable(t *testing.T) {
	s := newFakeStorage()
	h := NewHandlers(s, time.Hour)
	h.healthBucket = "my-bucket"
	// HeadObjectExists returns (false, nil) for missing key — S3 is reachable.
	req := httptest.NewRequest("GET", "/readyz", nil)
	rec := httptest.NewRecorder()
	h.HandleReadyz(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 (S3 reachable even if health-check key missing)", rec.Code)
	}
}

func TestHandleReadyz_HealthBucket_S3Error(t *testing.T) {
	h := NewHandlers(&failStorage{}, time.Hour)
	h.healthBucket = "my-bucket"
	req := httptest.NewRequest("GET", "/readyz", nil)
	rec := httptest.NewRecorder()
	h.HandleReadyz(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503 on S3 error", rec.Code)
	}
}
