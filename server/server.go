// Package server serves the exporter's metrics and landing page over HTTP.
package server

import (
	"net/http"
	"time"

	"github.com/githubexporter/github-exporter/exporter"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Server is the HTTP server for the exporter
type Server struct {
	Handler  http.Handler
	exporter *exporter.Exporter
}

// NewServer registers exp with a new Prometheus registry and returns a Server
// serving it on exp.MetricsPath, with a landing page on /.
func NewServer(exp *exporter.Exporter) *Server {
	// Use a dedicated registry rather than the global one, so each Server is
	// self-contained. The Go and process collectors match what the default
	// registry exposes.
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		// Collect is invoked by the prometheus client library on each scrape
		exp,
	)

	mux := http.NewServeMux()
	mux.Handle(exp.MetricsPath, promhttp.InstrumentMetricHandler(
		reg, promhttp.HandlerFor(reg, promhttp.HandlerOpts{}),
	))
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html>
		                <head><title>Github Exporter</title></head>
		                <body>
		                   <h1>GitHub Prometheus Metrics Exporter</h1>
						   <p>For more information, visit <a href=https://github.com/githubexporter/github-exporter>GitHub</a></p>
		                   <p><a href='` + exp.MetricsPath + `'>Metrics</a></p>
		                   </body>
		                </html>
		              `))
	})

	return &Server{Handler: mux, exporter: exp}
}

// Start serves HTTP until the listener fails, and returns that error.
func (s *Server) Start() error {
	srv := &http.Server{
		Addr:    ":" + s.exporter.ListenPort,
		Handler: s.Handler,
		// Bounds how long a client can take to send request headers. Scrapes
		// can be slow, so no write timeout is set.
		ReadHeaderTimeout: 10 * time.Second,
	}
	return srv.ListenAndServe()
}
