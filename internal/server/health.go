package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"
)

// readyz says whether every system that the server depends on accepts it: for people and alerts.
func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	log := r.Context().Value(callKey{}).(*call).log
	s.readyMu.Lock()
	defer s.readyMu.Unlock()
	if time.Since(s.readyAt) > readyFor {
		systems := []string{"database", "gitlab", "kubernetes"}
		errs := make([]error, len(systems))
		var wg sync.WaitGroup
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(r.Context(), s.databaseLimit)
			defer cancel()
			errs[0] = s.database.Ping(ctx)
		})
		wg.Go(func() { errs[1] = s.gitlab.Ping(r.Context()) })
		wg.Go(func() {
			var namespace struct{}
			_, errs[2] = s.kube.Get(r.Context(), "/api/v1/namespaces/default", &namespace)
		})
		wg.Wait()
		s.ready, s.readyAt = map[string]string{}, time.Now()
		for i, name := range systems {
			s.ready[name] = "ok"
			if errs[i] != nil {
				s.ready[name] = "unavailable"
				log.Warn("not ready", "system", name, "error", errs[i].Error())
			}
		}
	}
	status := http.StatusOK
	for _, state := range s.ready {
		if state != "ok" {
			status = http.StatusServiceUnavailable
		}
	}
	writeJSON(w, status, s.ready)
}

// servez says whether agents can be served, which needs the database alone: for a balancer, that would take
// every server away if it asked readyz while GitLab is down.
func (s *Server) servez(w http.ResponseWriter, r *http.Request) {
	s.servesMu.Lock()
	defer s.servesMu.Unlock()
	if time.Since(s.servesAt) > servesFor {
		ctx, cancel := context.WithTimeout(r.Context(), s.databaseLimit)
		defer cancel()
		var readOnly string // on the replica that a failover left behind
		err := s.database.QueryRow(ctx, "SHOW transaction_read_only").Scan(&readOnly)
		if err == nil && readOnly != "off" {
			err = errors.New("the database is read-only")
		}
		if err != nil {
			r.Context().Value(callKey{}).(*call).log.Warn("not serving", "error", err.Error())
		}
		s.serves, s.servesAt = err == nil, time.Now()
	}
	if !s.serves || s.stopping.Load() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
