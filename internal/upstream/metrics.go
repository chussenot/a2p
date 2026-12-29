package upstream

import (
	"errors"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// Calls times what the other systems answer, the database among them.
var Calls = prometheus.NewHistogramVec(prometheus.HistogramOpts{
	Name: "a2p_upstream_call_duration_seconds", Help: "Calls to gitlab, the clusters and the database, by their result.",
	Buckets: []float64{.001, .005, .01, .05, .1, .25, .5, 1, 2.5, 5, 10},
}, []string{"system", "result"})

// Observe counts a call. Its result is ok, or the text of one of the errors above.
func Observe(system string, began time.Time, err error) {
	result := "ok"
	for _, kind := range []error{ErrNotFound, ErrInvalid, ErrConflict, ErrRefused, ErrUnavailable} {
		if errors.Is(err, kind) {
			result = kind.Error()
		}
	}
	Calls.WithLabelValues(system, result).Observe(time.Since(began).Seconds())
}
