package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/chussenot/a2p/internal/capacity"
	"github.com/chussenot/a2p/internal/gitlab"
	"github.com/chussenot/a2p/internal/kube"
	"github.com/chussenot/a2p/internal/runplane"
	"github.com/chussenot/a2p/internal/store"
	"github.com/chussenot/a2p/internal/ucp"
	"github.com/chussenot/a2p/internal/upstream"
)

const (
	bodyLimit = 64 << 10
	readyFor  = 5 * time.Second
	prefix    = "/v1"
)

// Server answers agents.
type Server struct {
	config   *Config
	database *pgxpool.Pool
	log      *slog.Logger
	gitlab   *gitlab.Project
	kube     *kube.Client
	modules  *runplane.Registry
	profiles *ucp.Resolver
	metrics  metrics
	routes   http.Handler
	catalog  *catalog // for readers, apart: it has the database only

	requestLimit  time.Duration // for the work on one request
	databaseLimit time.Duration // for the database to answer
	stopLimit     time.Duration // longer, so that a stop cuts no request

	readyMu sync.Mutex
	readyAt time.Time
	ready   map[string]string
}

// New prepares a server with the registry in database. The modules execute every kind, with the same
// clients. It logs JSON lines to logs.
func New(c *Config, project *gitlab.Project, cluster *kube.Client, modules *runplane.Registry, database *pgxpool.Pool, logs io.Writer) *Server {
	s := &Server{
		config:   c,
		database: database,
		log:      slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: c.LogLevel})),
		gitlab:   project,
		kube:     cluster,
		modules:  modules,
		profiles: ucp.NewResolver(c.loopback()),
		metrics:  newMetrics(),

		requestLimit:  45 * time.Second,
		databaseLimit: 10 * time.Second,
		stopLimit:     50 * time.Second,
	}
	profile := ucp.ProfileHandler(c.PublicURL)
	mux := http.NewServeMux()
	mux.Handle("/.well-known/ucp", methods{http.MethodGet: profile.ServeHTTP, http.MethodHead: profile.ServeHTTP})
	mux.Handle("/healthz", methods{http.MethodGet: func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}})
	mux.Handle("/readyz", methods{http.MethodGet: s.readyz})
	mux.Handle(prefix+"/kinds", methods{http.MethodGet: s.operation("", s.listKinds)})
	mux.Handle(prefix+"/capacities", methods{http.MethodGet: s.operation("", s.list), http.MethodPost: s.operation(capacity.Create, s.create)})
	mux.Handle(prefix+"/capacities/{id}", methods{http.MethodGet: s.operation("", s.inspect), http.MethodPut: s.operation(capacity.Change, s.change)})
	mux.Handle(prefix+"/capacities/{id}/history", methods{http.MethodGet: s.operation("", s.history)})
	mux.Handle(prefix+"/capacities/{id}/release", methods{http.MethodPost: s.operation(capacity.Release, s.release)})
	s.catalog = &catalog{database: database, modules: modules, databaseLimit: s.databaseLimit, turns: make(chan struct{}, catalogTurns)}
	s.catalog.routes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, &ucp.Error{Status: http.StatusNotFound, Code: "not_found", Content: "There is no such path."})
	})
	s.routes = mux
	return s
}

// httpServer bounds what a client can take of the server. The time to write covers the work
// on the request.
func (s *Server) httpServer() *http.Server {
	return &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}
}

// Run serves, delivers what was accepted before, follows what the owner decides and observes the
// Capacities, until ctx is done. Then it finishes the requests under way.
func (s *Server) Run(ctx context.Context) error {
	server := s.httpServer()
	if s.config.TLS != nil {
		certificate, err := tls.LoadX509KeyPair(s.config.TLS.CertificateFile, s.config.TLS.KeyFile)
		if err != nil {
			return err
		}
		server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS13}
	}
	listener, err := net.Listen("tcp", s.config.Listen)
	if err != nil {
		return err
	}
	s.log.Info("listening", "address", listener.Addr().String(), "tls", s.config.TLS != nil)
	var background sync.WaitGroup
	defer background.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if s.config.MetricsListen != "" {
		apart, err := net.Listen("tcp", s.config.MetricsListen)
		if err != nil {
			return err
		}
		s.log.Info("metrics", "address", apart.Addr().String())
		numbers := &http.Server{Handler: s.metricsHandler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second}
		background.Go(func() {
			if err := numbers.Serve(apart); !errors.Is(err, http.ErrServerClosed) {
				s.log.Error("metrics", "error", err.Error())
			}
		})
		context.AfterFunc(ctx, func() { _ = numbers.Close() })
	}
	for range deliverers {
		background.Go(func() { s.deliverDue(ctx) })
	}
	background.Go(func() { s.follow(ctx) })
	for range observing {
		background.Go(func() { s.observeDue(ctx) })
	}
	ended := make(chan error, 1)
	go func() {
		if s.config.TLS != nil {
			ended <- server.ServeTLS(listener, "", "")
		} else {
			ended <- server.Serve(listener)
		}
	}()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
	}
	s.log.Info("stopping")
	limit, cancel := context.WithTimeout(context.Background(), s.stopLimit)
	defer cancel()
	if err := server.Shutdown(limit); err != nil {
		return errors.Join(errors.New("a request was cut off"), server.Close())
	}
	return nil
}

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// call is what a request leaves for its log line.
type call struct {
	id    string
	agent string
	// reader is the name of the reader of a call of the catalog, which has no agent.
	reader string
	// version is that of the capability which was negotiated with the agent's profile, as the
	// server last read it. Every later step of the request follows it.
	version string
	log     *slog.Logger
	status  int
}

type callKey struct{}

type statusWriter struct {
	http.ResponseWriter
	call *call
}

func (w statusWriter) WriteHeader(status int) {
	if w.call.status == 0 {
		w.call.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w statusWriter) Write(b []byte) (int, error) {
	if w.call.status == 0 {
		w.call.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// ServeHTTP gives each request an id, a time limit and a log line.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	c := &call{id: r.Header.Get("Request-Id")}
	if !requestIDPattern.MatchString(c.id) {
		c.id = rand.Text()
	}
	c.log = s.log.With("request_id", c.id)
	w.Header().Set("Request-Id", c.id)
	// An agent that hangs up does not cut a write in two.
	detached := context.WithoutCancel(r.Context())
	ctx, cancel := context.WithTimeout(context.WithValue(detached, callKey{}, c), s.requestLimit)
	defer cancel()
	r = r.WithContext(ctx)
	out := statusWriter{w, c}
	defer func() {
		if p := recover(); p != nil {
			c.log.Error("panic", "value", fmt.Sprint(p))
			if c.status == 0 {
				writeError(out, errInternal)
			}
		}
		who, name := "agent", c.agent
		if strings.HasPrefix(r.URL.Path, catalogPrefix+"/") {
			who, name = "reader", c.reader
		}
		c.log.Info("request", "method", r.Method, "route", r.Pattern, "status", c.status,
			"duration_ms", time.Since(start).Milliseconds(), who, name)
		method := r.Method
		if !slices.Contains([]string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut}, method) {
			method = "other" // a client can send any word
		}
		s.metrics.duration.WithLabelValues(method, r.Pattern, strconv.Itoa(c.status)).Observe(time.Since(start).Seconds())
	}()
	if r.URL.Path != path.Clean(r.URL.Path) {
		// The mux would answer with a redirect.
		writeError(out, &ucp.Error{Status: http.StatusNotFound, Code: "not_found", Content: "There is no such path."})
		return
	}
	s.routes.ServeHTTP(out, r)
}

// methods is the handler of one path.
type methods map[string]http.HandlerFunc

func (m methods) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, ok := m[r.Method]; ok {
		h(w, r)
		return
	}
	var allowed []string
	for method := range m {
		allowed = append(allowed, method)
	}
	slices.Sort(allowed)
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, &ucp.Error{Status: http.StatusMethodNotAllowed, Code: "method_not_allowed", Content: "This path has no such method."})
}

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

// request is an operation asked by an authenticated agent.
type request struct {
	*http.Request
	agent *store.Agent
	log   *slog.Logger // names the agent
	call  *call
}

// kind returns the kind of this name, or nil when the server has none or the version that the
// agent negotiated does not: a kind that came later does not exist for it, and is refused
// wherever an unknown one is.
func (r request) kind(name string) *capacity.Kind {
	if k := capacity.Lookup(name); k != nil && k.In(r.call.version) {
		return k
	}
	return nil
}

// parseID returns nil when no Capacity of the negotiated version can have this id.
func (r request) parseID(id string) (*capacity.Kind, string) {
	k, name := capacity.ParseID(id)
	if k == nil || !k.In(r.call.version) {
		return nil, ""
	}
	return k, name
}

// answer is a success. A write also names its Capacity.
type answer struct {
	status   int
	location string
	body     map[string]any
}

var (
	errInternal     = &ucp.Error{Status: http.StatusInternalServerError, Code: "internal_error", Content: "The server failed. Its log has the request id."}
	errUnauthorized = &ucp.Error{Status: http.StatusUnauthorized, Code: "unauthorized", Content: "A valid bearer token is required."}
	errSuspended    = &ucp.Error{Status: http.StatusForbidden, Code: "forbidden", Content: "This agent is suspended."}
)

// operation authenticates the agent, agrees on UCP with it, and only then runs f. action is
// that of a write, for the audit trail: f logs what it refuses, operation what never gets there.
func (s *Server) operation(action string, f func(context.Context, request) (answer, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c := r.Context().Value(callKey{}).(*call)
		a, err := s.admit(r, c)
		var result answer
		if err == nil {
			result, err = f(r.Context(), request{r, a, c.log.With("agent", a.Name), c})
		} else if action != "" {
			c.log.Info("write", "agent", c.agent, "action", action, "capacity", shortened(r.PathValue("id")), "outcome", codeOf(err))
		}
		if err != nil {
			s.metrics.requests.WithLabelValues(cmp.Or(action, "read"), codeOf(err)).Inc()
			s.fail(w, c, err)
			return
		}
		s.metrics.requests.WithLabelValues(cmp.Or(action, "read"), "ok").Inc()
		result.body["ucp"] = ucp.Success(c.version)
		if result.location != "" {
			w.Header().Set("Location", result.location)
		}
		writeJSON(w, result.status, result.body)
	}
}

func (s *Server) admit(r *http.Request, c *call) (*store.Agent, error) {
	a, err := s.authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		return nil, err
	}
	c.agent = a.Name
	if a.Status != store.Active {
		return nil, errSuspended
	}
	profile, err := ucp.AgentProfile(r.Header)
	if err != nil {
		return nil, err
	}
	if profile != a.Profile {
		return nil, &ucp.Error{Status: http.StatusForbidden, Code: "forbidden", Content: "The token does not belong to the agent of this profile."}
	}
	c.version, err = s.profiles.Negotiate(r.Context(), profile)
	return a, err
}

// authenticate reads the registry at each request, so that what an administrator changes counts
// from the next one, on every server.
func (s *Server) authenticate(ctx context.Context, header string) (*store.Agent, error) {
	scheme, token, _ := strings.Cut(header, " ")
	if !strings.EqualFold(scheme, "Bearer") || token == "" {
		return nil, errUnauthorized
	}
	ctx, cancel := context.WithTimeout(ctx, s.databaseLimit)
	defer cancel()
	a, err := store.Authenticate(ctx, s.database, token)
	if errors.Is(err, store.ErrUnauthenticated) {
		return nil, errUnauthorized
	}
	if err != nil {
		return nil, fmt.Errorf("database: %w: %w", upstream.ErrUnavailable, err)
	}
	return a, nil
}

// outcome is a request that was understood and cannot be satisfied: UCP answers it with 200.
type outcome struct {
	code     string
	messages []ucp.Message
	// former says why to an agent whose version of the capability does not have the code, and
	// names no Capacity of a kind that came later.
	former string
}

func (o *outcome) Error() string { return o.code }

func refuse(code, format string, args ...any) *outcome {
	severity := "recoverable"
	switch code {
	case "not_found", "name_unavailable", "already_released", "capabilities_incompatible":
		severity = "unrecoverable"
	}
	return &outcome{code: code, messages: []ucp.Message{{Type: "error", Code: code, Content: fmt.Sprintf(format, args...), Severity: severity}}}
}

func (s *Server) fail(w http.ResponseWriter, c *call, err error) {
	var protocol *ucp.Error
	var business *outcome
	envelope := ucp.Failure(c.version)
	switch {
	case errors.Is(err, ucp.ErrIncompatible):
		business = refuse("capabilities_incompatible", "The agent's profile does not declare %s in a version this server has: %s.",
			ucp.CapabilityName, strings.Join(ucp.Versions, ", "))
		envelope = ucp.IncompatibleEnvelope()
	case errors.As(err, &business), errors.As(err, &protocol):
	case errors.Is(err, upstream.ErrUnavailable):
		c.log.Warn("upstream", "error", err.Error())
		protocol = &ucp.Error{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable", Content: "A system the server depends on did not answer. Try again."}
	default:
		c.log.Error("upstream", "error", err.Error())
		protocol = &ucp.Error{Status: http.StatusBadGateway, Code: "upstream_refused", Content: "A system the server depends on refused the server's request."}
	}
	if business != nil && !ucp.HasOutcome(c.version, business.code) {
		// A client of that version may refuse a code it does not know: it gets a protocol error
		// that it has (ADR-0016), and the log keeps the code.
		c.log.Info("refused without a code of the negotiated version", "code", business.code, "version", c.version)
		protocol, business = &ucp.Error{Status: http.StatusForbidden, Code: "forbidden", Content: business.former}, nil
		if protocol.Content == "" {
			protocol.Content = "The request is refused for a reason that this version of the capability cannot name."
		}
	}
	if business != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ucp": envelope, "messages": business.messages})
		return
	}
	writeError(w, protocol)
}

func writeError(w http.ResponseWriter, e *ucp.Error) {
	switch e.Status {
	case http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", "Bearer")
	case http.StatusServiceUnavailable:
		w.Header().Set("Retry-After", "5")
	}
	writeJSON(w, e.Status, map[string]string{"code": e.Code, "content": e.Content})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	content, err := json.Marshal(body)
	if err != nil {
		status, content = http.StatusInternalServerError, []byte(`{"code":"internal_error","content":"The answer could not be written."}`)
	}
	w.Header().Set("Content-Type", "application/json")
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_, _ = w.Write(append(content, '\n'))
}

func invalidRequest(format string, args ...any) *ucp.Error {
	return &ucp.Error{Status: http.StatusBadRequest, Code: "invalid_request", Content: fmt.Sprintf(format, args...)}
}

// readBody returns the body of a write, which the fingerprint needs as it was sent.
func readBody(r request, optional bool) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, bodyLimit+1))
	if err != nil {
		return nil, invalidRequest("The body could not be read.")
	}
	if len(body) > bodyLimit {
		return nil, &ucp.Error{Status: http.StatusRequestEntityTooLarge, Code: "body_too_large", Content: "The body is larger than 64 KiB."}
	}
	if len(body) == 0 && optional {
		return body, nil
	}
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return nil, &ucp.Error{Status: http.StatusUnsupportedMediaType, Code: "unsupported_media_type", Content: "The content type must be application/json."}
	}
	return body, nil
}

// fields reads an object that has exactly the fields named, each once.
func fields(body []byte, names ...string) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := jsonv2.Unmarshal(body, &object); err != nil || object == nil {
		return nil, invalidRequest("The body is not a JSON object.")
	}
	for name := range object {
		if !slices.Contains(names, name) {
			return nil, invalid(capacity.Problem{Path: capacity.JSONPath("$", name), Content: "not a field of this request"})
		}
	}
	for _, name := range names {
		if _, ok := object[name]; !ok {
			return nil, invalid(capacity.Problem{Path: "$." + name, Content: name + " is required"})
		}
	}
	return object, nil
}

// invalid is the outcome of parameters that no agent could ask for.
func invalid(problems ...capacity.Problem) *outcome { return refuseAll("invalid_parameters", problems) }

func refuseAll(code string, problems []capacity.Problem) *outcome {
	o := &outcome{code: code}
	for _, p := range problems {
		o.messages = append(o.messages, ucp.Message{Type: "error", Code: code, Path: p.Path, Content: p.Content, Severity: "recoverable"})
	}
	return o
}
