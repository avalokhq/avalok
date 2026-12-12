// Package telemetry holds Avalok's Prometheus metrics. They are served on the internal port
// (/metrics, default 9090) and scraped by the ServiceMonitor in the Helm chart.
package telemetry

import (
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Registry is the process-wide registry (Go and process collectors included).
var Registry = prometheus.NewRegistry()

var (
	// HTTPRequests counts API requests by route pattern and status class.
	HTTPRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "avalok_http_requests_total", Help: "HTTP requests served, by method, route and status code class.",
	}, []string{"method", "route", "code"})

	// HTTPDuration measures API latency.
	HTTPDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name: "avalok_http_request_duration_seconds", Help: "HTTP request latency.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"method", "route"})

	// WSClients is the number of open live-tail WebSockets on this replica.
	WSClients = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "avalok_ws_clients", Help: "Open live-tail WebSocket connections.",
	})

	// WSSubscriptions is the number of active stream subscriptions on this replica.
	WSSubscriptions = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "avalok_ws_subscriptions", Help: "Active live-tail subscriptions.",
	})

	// WSDroppedLines counts lines dropped because a browser could not keep up.
	WSDroppedLines = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "avalok_ws_dropped_lines_total", Help: "Log lines dropped for slow WebSocket clients.",
	})

	// HubUpstreams is the number of running upstreams (one per watched source/path) on a hub.
	HubUpstreams = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "avalok_hub_upstreams", Help: "Running upstream log streams on this hub.",
	})

	// HubUpstreamErrors counts upstream failures by source kind.
	HubUpstreamErrors = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "avalok_hub_upstream_errors_total", Help: "Upstream stream errors, by source kind.",
	}, []string{"kind"})

	// HubLines counts lines received from upstreams.
	HubLines = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "avalok_hub_lines_total", Help: "Log lines received from upstreams.",
	})

	// AgentsConnected is the number of agents connected to this hub.
	AgentsConnected = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "avalok_agents_connected", Help: "Agents connected to this hub.",
	})

	// DBUp is 1 when the last database ping succeeded.
	DBUp = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "avalok_db_up", Help: "1 if the database answered the last health check.",
	})

	// WorkerJobRuns counts background job runs by job and outcome.
	WorkerJobRuns = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "avalok_worker_job_runs_total", Help: "Background job runs, by job and outcome.",
	}, []string{"job", "outcome"})

	// AuditDropped counts audit events that could not be stored.
	AuditDropped = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "avalok_audit_dropped_total", Help: "Audit events that could not be queued for the database.",
	})

	// BuildInfo is always 1, labelled with version information.
	BuildInfo = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "avalok_build_info", Help: "Build information.",
	}, []string{"version", "commit", "role"})
)

func init() {
	Registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		HTTPRequests, HTTPDuration, WSClients, WSSubscriptions, WSDroppedLines,
		HubUpstreams, HubUpstreamErrors, HubLines, AgentsConnected,
		DBUp, WorkerJobRuns, AuditDropped, BuildInfo,
	)
}

// Handler serves the metrics in the Prometheus text format.
func Handler() http.Handler {
	return promhttp.HandlerFor(Registry, promhttp.HandlerOpts{Registry: Registry})
}
