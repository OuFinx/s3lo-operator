// Package proxy wires the s3lo OCI serving engine into a node-local daemon.
//
// The OCI protocol, blob resolution, chunk assembly, caching and signature
// checking all live in github.com/OuFinx/s3lo/v3/pkg/serve. This package exists
// only to supply what is specific to running on a Kubernetes node: environment
// configuration, Prometheus metrics, and the HTTP servers themselves.
//
// Keeping the protocol in one place is what lets a chunked bucket work here at
// all: a chunked layer has no single object to redirect to, so it has to be
// assembled by whoever serves it, and that logic should not exist twice.
package proxy

import (
	"net"
	"net/http"
	"time"

	"github.com/OuFinx/s3lo/v3/pkg/serve"
	"github.com/OuFinx/s3lo/v3/pkg/storage"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// ServerConfig holds all configuration for the OCI proxy server.
type ServerConfig struct {
	Host            string // empty = all interfaces
	Port            string
	PresignTTL      time.Duration
	CacheMaxEntries int
	CacheDir        string
	CacheTTL        time.Duration
	S3MaxConcurrent int
	HealthBucket    string
	Verifier        *serve.Verifier
	Metrics         *Metrics // nil = no metrics
}

const (
	defaultCacheMaxEntries = 10000
	defaultCacheTTL        = 5 * time.Minute
	// readHeaderTimeout drops clients that open a connection and never finish the request.
	readHeaderTimeout = 10 * time.Second
)

// NewServer creates the OCI proxy HTTP server.
//
// The engine runs in multi-bucket mode: pods address images as
// <node-proxy>/<bucket>/<image>:<tag>, so the bucket comes from the request path
// rather than from configuration.
func NewServer(client storage.Backend, cfg ServerConfig) *http.Server {
	maxEntries := cfg.CacheMaxEntries
	if maxEntries == 0 {
		maxEntries = defaultCacheMaxEntries
	}
	cacheTTL := cfg.CacheTTL
	if cacheTTL == 0 {
		cacheTTL = defaultCacheTTL
	}

	cache := serve.NewCache(maxEntries, cacheTTL)
	if cfg.CacheDir != "" {
		cache = serve.NewDiskCache(maxEntries, cacheTTL, cfg.CacheDir)
	}

	engine := serve.NewServer(serve.Server{
		Client:               client,
		PresignTTL:           cfg.PresignTTL,
		Cache:                cache,
		Verifier:             cfg.Verifier,
		Observer:             cfg.Metrics.observer(),
		MaxConcurrentStorage: cfg.S3MaxConcurrent,
		HealthBucket:         cfg.HealthBucket,
	})

	return &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, cfg.Port),
		Handler:           engine,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}

// NewMetricsServer returns the HTTP server exposing /metrics.
func NewMetricsServer(port string, reg *prometheus.Registry) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	return &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
	}
}
