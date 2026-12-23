package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/OuFinx/s3lo-operator/pkg/proxy"
	"github.com/OuFinx/s3lo-operator/pkg/setup"
	"github.com/OuFinx/s3lo/v3/pkg/serve"
	"github.com/OuFinx/s3lo/v3/pkg/storage"
	"github.com/prometheus/client_golang/prometheus"
)

func main() {
	// The registry has no authentication and serves every bucket the node role can
	// read, so it only listens on loopback: containerd runs on the same host.
	host := envOr("S3LO_HOST", "127.0.0.1")
	port := envOr("S3LO_PORT", "5732")
	certsDir := envOr("S3LO_CERTS_DIR", "/etc/containerd/certs.d")

	presignTTL, err := time.ParseDuration(envOr("S3LO_PRESIGN_TTL", "1h"))
	if err != nil {
		log.Fatalf("Invalid S3LO_PRESIGN_TTL: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := setup.WriteHostsConfig(certsDir, port); err != nil {
		log.Fatalf("Failed to write containerd config: %v", err)
	}
	log.Printf("Wrote containerd hosts config to %s", setup.HostsConfigPath(certsDir))

	// S3LO_ENDPOINT points the daemon at an S3-compatible service (MinIO, Ceph,
	// Cloudflare R2). Unset means real AWS S3.
	storageCtx := ctx
	if endpoint := os.Getenv("S3LO_ENDPOINT"); endpoint != "" {
		storageCtx = storage.WithEndpoint(ctx, endpoint)
		log.Printf("Using S3-compatible endpoint %s", endpoint)
	}
	client, err := storage.NewBackendFromRef(storageCtx, "s3://")
	if err != nil {
		log.Fatalf("Failed to create storage client: %v", err)
	}

	var verifier *serve.Verifier
	if os.Getenv("S3LO_VERIFY_SIGNATURES") == "true" {
		keyRef := os.Getenv("S3LO_KEY_REF")
		if keyRef == "" {
			log.Fatal("S3LO_KEY_REF must be set when S3LO_VERIFY_SIGNATURES=true")
		}
		v, err := serve.NewVerifier(ctx, keyRef)
		if err != nil {
			log.Fatalf("Failed to load signing key %q: %v", keyRef, err)
		}
		verifier = v
		log.Printf("Signature verification enabled (key: %s)", keyRef)
	}

	var cacheMaxEntries int
	if v := os.Getenv("S3LO_CACHE_MAX_ENTRIES"); v != "" {
		n, err2 := strconv.Atoi(v)
		if err2 != nil || n <= 0 {
			log.Fatalf("invalid S3LO_CACHE_MAX_ENTRIES: %q", v)
		}
		cacheMaxEntries = n
	}
	cacheTTL, err2 := time.ParseDuration(envOr("S3LO_CACHE_TTL", "5m"))
	if err2 != nil {
		log.Fatalf("Invalid S3LO_CACHE_TTL: %v", err2)
	}

	s3MaxConcurrent := 20
	if v := os.Getenv("S3LO_S3_MAX_CONCURRENT"); v != "" {
		n, err2 := strconv.Atoi(v)
		if err2 != nil || n <= 0 {
			log.Fatalf("invalid S3LO_S3_MAX_CONCURRENT: %q", v)
		}
		s3MaxConcurrent = n
	}

	metricsPort := envOr("S3LO_METRICS_PORT", "9090")
	reg := prometheus.NewRegistry()
	metrics := proxy.NewMetrics(reg)

	srv := proxy.NewServer(client, proxy.ServerConfig{
		Host:            host,
		Port:            port,
		PresignTTL:      presignTTL,
		CacheMaxEntries: cacheMaxEntries,
		CacheDir:        os.Getenv("S3LO_CACHE_DIR"),
		CacheTTL:        cacheTTL,
		S3MaxConcurrent: s3MaxConcurrent,
		HealthBucket:    os.Getenv("S3LO_HEALTH_BUCKET"),
		Verifier:        verifier,
		Metrics:         metrics,
	})
	metricsSrv := proxy.NewMetricsServer(metricsPort, reg)

	// A failing listener reports via errCh instead of log.Fatalf: Fatalf calls
	// os.Exit and would tear down the other (still-healthy) server and skip the
	// graceful shutdown and hosts.toml cleanup below.
	errCh := make(chan error, 2)
	go func() {
		log.Printf("s3lo-proxy listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("proxy server: %w", err)
		}
	}()
	go func() {
		log.Printf("metrics server listening on :%s", metricsPort)
		if err := metricsSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("metrics server: %w", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)

	var exitCode int
	select {
	case sig := <-sigCh:
		log.Printf("received %s, shutting down...", sig)
	case err := <-errCh:
		log.Printf("server error, shutting down: %v", err)
		exitCode = 1
	}

	// Remove the containerd hosts.toml so a torn-down node does not keep a mapping
	// to a now-dead proxy port (best-effort; the next pod rewrites it on start).
	if err := setup.RemoveHostsConfig(certsDir); err != nil {
		log.Printf("failed to remove containerd hosts config: %v", err)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	srv.Shutdown(shutdownCtx)
	metricsSrv.Shutdown(shutdownCtx)
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
