package proxy

import (
	"github.com/OuFinx/s3lo/v3/pkg/serve"
	"github.com/prometheus/client_golang/prometheus"
)

// Metrics holds Prometheus counters for the OCI proxy.
//
// It implements serve.Observer, which is how the engine reports activity without
// itself depending on Prometheus: the s3lo CLI ships no metrics stack, this
// daemon does, and the engine stays indifferent to both.
type Metrics struct {
	ManifestRequests *prometheus.CounterVec // labels: source="cache"|"storage"|"error"
	BlobRequests     *prometheus.CounterVec // labels: status="redirect"|"stream"|"chunked"|"error"
	S3Requests       *prometheus.CounterVec // labels: op="manifest_get"|"blob_head"|"blob_presign"|...
}

// NewMetrics registers and returns proxy metrics using the given registerer.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		ManifestRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s3lo_manifest_requests_total",
			Help: "Manifest requests by source (cache/storage/error).",
		}, []string{"source"}),
		BlobRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s3lo_blob_requests_total",
			Help: "Blob requests by outcome (redirect/stream/chunked/error).",
		}, []string{"status"}),
		S3Requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "s3lo_s3_requests_total",
			Help: "Outbound object-storage API calls by operation.",
		}, []string{"op"}),
	}
	reg.MustRegister(m.ManifestRequests, m.BlobRequests, m.S3Requests)
	return m
}

// ManifestServed implements serve.Observer.
func (m *Metrics) ManifestServed(source string) {
	m.ManifestRequests.WithLabelValues(source).Inc()
}

// BlobServed implements serve.Observer.
func (m *Metrics) BlobServed(status string) {
	m.BlobRequests.WithLabelValues(status).Inc()
}

// StorageCall implements serve.Observer.
func (m *Metrics) StorageCall(op string) {
	m.S3Requests.WithLabelValues(op).Inc()
}

// observer returns m as a serve.Observer, or nil when metrics are disabled.
// A typed nil pointer stored in an interface is not itself nil, so the check has
// to happen here rather than at the assignment site.
func (m *Metrics) observer() serve.Observer {
	if m == nil {
		return nil
	}
	return m
}
