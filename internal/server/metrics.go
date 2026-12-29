package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/upstream"
)

// metrics are what this process counts by itself. No label, here or below, has the name or the id of an agent,
// a Capacity or a request: they are many, and belong to people who may not read metrics (ADR-0024).
type metrics struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func newMetrics() metrics {
	return metrics{
		prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "a2p_requests_total", Help: "Operations that agents asked for, by the code of the answer.",
		}, []string{"operation", "outcome"}),
		prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "a2p_request_duration_seconds", Help: "HTTP requests.", Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, []string{"method", "route", "status"}),
	}
}

// metricsHandler answers /metrics, on an address of its own.
func (s *Server) metricsHandler() http.Handler {
	r := prometheus.NewRegistry()
	r.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), collectors.NewBuildInfoCollector(),
		upstream.Calls, s.metrics.requests, s.metrics.duration, figures{s})
	mux := http.NewServeMux()
	// What cannot be read now is missing, and the rest is there.
	mux.Handle("GET /metrics", promhttp.HandlerFor(r, promhttp.HandlerOpts{ErrorHandling: promhttp.ContinueOnError}))
	return mux
}

// figures are what the database and the credentials say at the time when the metrics are read.
type figures struct{ *Server }

func gauge(name, help string, labels ...string) *prometheus.Desc {
	return prometheus.NewDesc(name, help, labels, nil)
}

var (
	capacitiesNow     = gauge("a2p_capacities", "Capacities that have not ended.", "kind", "module", "placement", "phase")
	oldestNow         = gauge("a2p_oldest_seconds", "How long the Capacity that is longest in this phase is in it.", "kind", "module", "placement", "phase")
	waitingNow        = gauge("a2p_deliveries_waiting", "Accepted requests that GitLab does not have yet.")
	longestWaitNow    = gauge("a2p_delivery_oldest_seconds", "How long the oldest one waits, 0 without any.")
	observationAgeNow = gauge("a2p_observation_age_seconds", "Age of the oldest observation.", "module")
	evidenceAgeNow    = gauge("a2p_evidence_age_seconds", "Age of the oldest word of an engine, where a2p reads no other.", "module", "placement")
	evidenceMaxAge    = gauge("a2p_evidence_max_age_seconds", "The age from which on the placement does not count it.", "placement")
	credentialNow     = gauge("a2p_credential_expires_seconds", "How long a credential of a2p is still valid. One that does not end is missing.", "credential")
)

// Describe says nothing: which series there are depends on the database.
func (figures) Describe(chan<- *prometheus.Desc) {}

// Collect asks no other system than the database: metrics are for the time when one is away.
func (f figures) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second) // Prometheus waits 10
	defer cancel()
	set := func(d *prometheus.Desc, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, value, labels...)
	}
	for name, p := range f.modules.Placements {
		set(evidenceMaxAge, p.MaxAge().Seconds(), name)
	}
	ends := func(credential string, end time.Time, err error) {
		if err == nil {
			set(credentialNow, time.Until(end).Seconds(), credential)
		}
	}
	end, err := dayIn(f.config.GitLab.TokenExpiresFile)
	ends("gitlab", end, err)
	end, err = endOf(f.config.Kubernetes.TokenFile)
	ends(kube.System(""), end, err)
	for name, k := range f.config.Clusters {
		end, err = endOf(k.TokenFile)
		ends(kube.System(name), end, err)
	}
	now, err := store.ReadFigures(ctx, f.database)
	if err != nil {
		f.log.Warn("metrics", "system", "database", "error", err.Error())
		return
	}
	for _, p := range now.Phases {
		set(capacitiesNow, float64(p.Capacities), p.Kind, p.Module, p.Placement, p.Phase)
		set(oldestNow, p.Oldest, p.Kind, p.Module, p.Placement, p.Phase)
	}
	for _, o := range now.Seen {
		set(observationAgeNow, o.Age, o.Module)
	}
	for _, e := range now.Evidence {
		set(evidenceAgeNow, e.Age, e.Module, e.Placement)
	}
	set(waitingNow, float64(now.Waiting))
	set(longestWaitNow, now.LongestWait)
	if now.Password != nil {
		set(credentialNow, *now.Password, "database")
	}
}

// dayIn reads a day like 2027-01-31, from whose beginning on GitLab refuses a token.
func dayIn(file string) (time.Time, error) {
	day, err := os.ReadFile(file)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.DateOnly, strings.TrimSpace(string(day)))
}

// endOf reads the end of the token of a ServiceAccount.
func endOf(file string) (time.Time, error) {
	token, err := os.ReadFile(file)
	if err != nil {
		return time.Time{}, err
	}
	var claims struct {
		Expires int64 `json:"exp"`
	}
	if parts := strings.Split(string(token), "."); len(parts) == 3 {
		text, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			return time.Time{}, err
		}
		if err := json.Unmarshal(text, &claims); err != nil {
			return time.Time{}, err
		}
	}
	if claims.Expires == 0 {
		return time.Time{}, errors.New("no end in the token")
	}
	return time.Unix(claims.Expires, 0), nil
}
