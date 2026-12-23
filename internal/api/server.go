// Package api serves the REST API, the live-tail WebSocket, SSO endpoints and the embedded UI.
// The contract is documented in docs/design/v2-api.md.
package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/avalokhq/avalok/internal/audit"
	"github.com/avalokhq/avalok/internal/authn"
	"github.com/avalokhq/avalok/internal/authz"
	"github.com/avalokhq/avalok/internal/broker"
	"github.com/avalokhq/avalok/internal/config"
	"github.com/avalokhq/avalok/internal/connector"
	"github.com/avalokhq/avalok/internal/hub"
	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/netutil"
	"github.com/avalokhq/avalok/internal/secrets"
	"github.com/avalokhq/avalok/internal/store"
	"github.com/avalokhq/avalok/internal/telemetry"
	"github.com/avalokhq/avalok/internal/worker"
)

// LogSource returns recent server log lines for the support bundle.
type LogSource interface {
	Recent() []string
}

// Deps are the server's collaborators.
type Deps struct {
	Config  *config.Config
	Store   *store.Store
	Auth    *authn.Service
	Audit   *audit.Log
	Broker  broker.Broker
	Fabric  hub.Fabric
	Gateway *hub.Gateway   // nil when this process runs no hub (agent endpoints live on hub pods)
	Worker  *worker.Worker // optional, for diagnostics
	Box     *secrets.Box
	Logs    LogSource // optional
	Log     *slog.Logger
	Started time.Time
}

// Server is the HTTP API.
type Server struct {
	Deps
	cfg      *config.Config
	trusted  netutil.Proxies
	limiter  *rateLimiter
	subjects *subjectCache
	streams  *streamRegistry
	unsub    []broker.Subscription
}

// New builds the server and subscribes to invalidation events.
func New(d Deps) *Server {
	s := &Server{Deps: d, cfg: d.Config, limiter: newRateLimiter(), subjects: newSubjectCache(), streams: newStreamRegistry()}
	s.trusted = netutil.ParseProxies(d.Config.Server.TrustedProxies)
	if d.Broker != nil {
		for _, subj := range []string{broker.EventPolicyChanged, broker.EventUserChanged} {
			if sub, err := d.Broker.Subscribe(subj, func([]byte) {
				s.subjects.clear()
				s.streams.recheckAll()
			}); err == nil {
				s.unsub = append(s.unsub, sub)
			}
		}
	}
	return s
}

// Close releases subscriptions.
func (s *Server) Close() {
	for _, u := range s.unsub {
		u.Unsubscribe()
	}
}

// Drain tells every WebSocket client to reconnect elsewhere (graceful shutdown).
func (s *Server) Drain() { s.streams.drain() }

// policyChanged invalidates cached access everywhere (this replica and others via the broker).
func (s *Server) policyChanged() {
	s.subjects.clear()
	s.streams.recheckAll()
	if s.Broker != nil {
		_ = s.Broker.Publish(broker.EventPolicyChanged, []byte("{}"))
	}
}

// ---- request context ----

type reqCtx struct {
	P   *authn.Principal
	Sub *authz.Subject
	IP  string
}

func (rc *reqCtx) admin() bool { return rc.Sub != nil && rc.Sub.Admin }

func (rc *reqCtx) actor() (string, string) {
	if rc.P == nil || rc.P.User == nil {
		return "", ""
	}
	return rc.P.User.ID, rc.P.User.Email
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, rc *reqCtx) error

// authed wraps a handler with authentication, CSRF protection and per-user rate limits.
func (s *Server) authed(h handlerFunc) http.HandlerFunc {
	return s.guard("", h)
}

// adminOnly is authed plus a global-admin check.
func (s *Server) adminOnly(h handlerFunc) http.HandlerFunc {
	return s.guard(permAdmin, h)
}

// need is authed plus a check that the caller's global role includes perm.
func (s *Server) need(perm authz.Permission, h handlerFunc) http.HandlerFunc {
	return s.guard(perm, h)
}

// allowedBeforePasswordChange are the calls a session with a generated password may make:
// enough for the profile page to load and change it, nothing else (not even new API tokens).
var allowedBeforePasswordChange = map[string]bool{
	"GET /api/v1/me":           true,
	"PUT /api/v1/me/password":  true,
	"GET /api/v1/me/security":  true,
	"GET /api/v1/me/tokens":    true,
	"POST /api/v1/auth/logout": true,
}

// permAdmin marks admin-only routes in guard.
const permAdmin authz.Permission = "admin"

func (s *Server) guard(perm authz.Permission, h handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ip := s.clientIP(r)
		p, err := s.Auth.Authenticate(r.Context(), r)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if p.Session != nil && isMutating(r.Method) {
			if err := s.checkCSRF(r); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if p.Session != nil && p.User.MustChangePassword && !allowedBeforePasswordChange[r.Method+" "+r.URL.Path] {
			s.fail(w, r, newErr(http.StatusForbidden, "password_change_required", "Set a new password before doing anything else.").
				withHint("Open your profile and change the generated password."))
			return
		}
		if lim := s.cfg.Limits.RequestsPerMinute; lim > 0 && !s.limiter.allow("u:"+p.User.ID, lim) {
			w.Header().Set("Retry-After", "30")
			s.fail(w, r, errRateLimited)
			return
		}
		sub, err := s.subjectFor(r.Context(), p.User)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		rc := &reqCtx{P: p, Sub: sub, IP: ip}
		switch {
		case perm == permAdmin && !sub.Admin:
			s.fail(w, r, errForbidden("Only administrators can do this."))
			return
		case perm != "" && perm != permAdmin && !sub.Has(perm):
			s.fail(w, r, errForbidden("Your role doesn't allow this.").withHint("Ask an administrator if you need it."))
			return
		}
		if err := h(w, r, rc); err != nil {
			s.fail(w, r, err)
		}
	}
}

// public wraps an unauthenticated handler with a per-IP rate limit.
func (s *Server) public(perMinute int, h func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if perMinute > 0 && !s.limiter.allow("ip:"+s.clientIP(r)+":"+r.URL.Path, perMinute) {
			w.Header().Set("Retry-After", "60")
			s.fail(w, r, errRateLimited)
			return
		}
		if err := h(w, r); err != nil {
			s.fail(w, r, err)
		}
	}
}

func (s *Server) subjectFor(ctx context.Context, u *model.User) (*authz.Subject, error) {
	if sub := s.subjects.get(u.ID); sub != nil {
		return sub, nil
	}
	sub, err := s.Store.SubjectFor(ctx, u)
	if err != nil {
		return nil, err
	}
	s.subjects.put(u.ID, sub)
	return sub, nil
}

func isMutating(m string) bool {
	return m == http.MethodPost || m == http.MethodPut || m == http.MethodPatch || m == http.MethodDelete
}

// checkCSRF requires X-Avalok-Request: 1 plus a same-origin Origin/Referer for cookie requests.
func (s *Server) checkCSRF(r *http.Request) error {
	if r.Header.Get("X-Avalok-Request") != "1" {
		return errForbidden("Missing X-Avalok-Request header (CSRF protection). Use the Avalok UI or an API token.")
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	if origin == "" {
		return nil // non-browser client sending the custom header; browsers always send Origin on POST
	}
	u, err := url.Parse(origin)
	if err != nil {
		return errForbidden("Invalid Origin header.")
	}
	if pub := s.Auth.PublicURL(); pub != nil {
		if strings.EqualFold(u.Host, pub.Host) {
			return nil
		}
	}
	if strings.EqualFold(u.Host, r.Host) || strings.EqualFold(u.Host, r.Header.Get("X-Forwarded-Host")) {
		return nil
	}
	return errForbidden("Cross-site request blocked. If Avalok is behind a proxy, set AVALOK_PUBLIC_URL to the address users open.")
}

// remoteIP is the address of the direct peer (the proxy, when there is one).
func remoteIP(r *http.Request) net.IP { return netutil.RemoteIP(r) }

// clientIP returns the caller's IP, honouring X-Forwarded-For only from trusted proxies.
func (s *Server) clientIP(r *http.Request) string { return s.trusted.ClientIP(r) }

func (s *Server) isTrusted(ip net.IP) bool { return s.trusted.Trusts(ip) }

// ---- errors ----

// apiError is an RFC 9457 problem.
type apiError struct {
	Status  int               `json:"status"`
	Title   string            `json:"title"`
	Type    string            `json:"type"`
	Detail  string            `json:"detail,omitempty"`
	Hint    string            `json:"hint,omitempty"`
	Code    string            `json:"code"`
	Fields  map[string]string `json:"field_errors,omitempty"`
	Details map[string]any    `json:"details,omitempty"`
}

func (e *apiError) Error() string { return e.Detail }

func newErr(status int, code, detail string) *apiError {
	return &apiError{Status: status, Code: code, Detail: detail, Type: "about:blank", Title: http.StatusText(status)}
}

func (e *apiError) withHint(h string) *apiError { e.Hint = h; return e }

var errRateLimited = newErr(http.StatusTooManyRequests, "rate_limited", "Too many requests. Slow down and retry shortly.")

func errForbidden(detail string) *apiError {
	return newErr(http.StatusForbidden, "forbidden", detail)
}

func errNotFound(what string) *apiError {
	return newErr(http.StatusNotFound, "not_found", what+" not found.")
}

func errBadRequest(detail string) *apiError {
	return newErr(http.StatusBadRequest, "bad_request", detail)
}

func errInvalid(field, msg string) *apiError {
	e := newErr(http.StatusUnprocessableEntity, "validation_failed", msg)
	if field != "" {
		e.Fields = map[string]string{field: msg}
	}
	return e
}

func errUpstream(err error) *apiError {
	return newErr(http.StatusBadGateway, "upstream_error", err.Error()).
		withHint("The source itself returned an error. Check the source's connection with Test, or its health in the catalog.")
}

// fail writes err as problem+json, mapping known error types to status codes.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apiError
	var ve *connector.ValidationError
	var iu *store.InUseError
	var se *authn.SSOError
	switch {
	case errors.As(err, &ae):
	case errors.As(err, &ve):
		ae = newErr(http.StatusUnprocessableEntity, "validation_failed", firstField(ve.Fields))
		ae.Fields = ve.Fields
	case errors.As(err, &iu):
		ae = newErr(http.StatusConflict, "in_use", "Still used by "+strconv.Itoa(iu.Count)+" "+iu.What+".")
		ae.Details = map[string]any{"used_by": map[string]int{iu.What: iu.Count}}
		ae.Hint = "Remove or move those first, or delete with cascade."
	case errors.Is(err, store.ErrNotFound), errors.Is(err, connector.ErrNotFound):
		ae = errNotFound("The requested item was")
	case errors.Is(err, store.ErrConflict):
		ae = newErr(http.StatusConflict, "conflict", strings.TrimPrefix(err.Error(), "already exists: ")+" is already taken; choose another name.")
	case errors.Is(err, connector.ErrNotSupported):
		ae = newErr(http.StatusBadRequest, "not_supported", err.Error())
	case errors.Is(err, authn.ErrUnauthenticated):
		ae = newErr(http.StatusUnauthorized, "unauthenticated", "Please sign in.")
	case errors.Is(err, authn.ErrDisabled):
		ae = newErr(http.StatusForbidden, "disabled", "Your account is disabled. Ask an administrator.")
	case errors.Is(err, authn.ErrBadCredentials):
		ae = newErr(http.StatusUnauthorized, "unauthenticated", "Wrong username or password.")
	case errors.Is(err, authn.ErrLocked):
		ae = newErr(http.StatusTooManyRequests, "rate_limited", "Too many failed attempts. Try again in 15 minutes.").
			withHint("An administrator can unlock your account in Admin → Users. For the built-in admin, run `avalok admin reset-password` on the server.")
		w.Header().Set("Retry-After", "900")
	case errors.Is(err, authn.ErrLocalDisabled):
		ae = newErr(http.StatusForbidden, "forbidden", "Local login is turned off. Use single sign-on.")
	case errors.Is(err, authn.ErrTokenInvalid):
		ae = newErr(http.StatusGone, "token_invalid", "This link has expired or was already used.").
			withHint("Ask an administrator for a new link.")
	case errors.Is(err, authn.ErrBadMFACode):
		ae = errInvalid("code", "That code is not correct. Check your authenticator app and try again.")
	case errors.Is(err, authn.ErrMFANotEnabled):
		ae = newErr(http.StatusConflict, "conflict", "Two-factor authentication is not on for this account.")
	case errors.Is(err, authn.ErrMFAAlreadyOn):
		ae = newErr(http.StatusConflict, "conflict", "Two-factor authentication is already on.")
	case errors.Is(err, authn.ErrMFANotPending):
		ae = newErr(http.StatusConflict, "conflict", "Start setting up two-factor authentication first.")
	case errors.Is(err, authn.ErrNoLocalPassword):
		ae = newErr(http.StatusConflict, "conflict", "This account signs in with single sign-on and has no local password.")
	case errors.Is(err, authn.ErrProviderNotFound):
		ae = errNotFound("Sign-in provider")
	case errors.As(err, &se):
		ae = newErr(http.StatusBadGateway, se.Code, se.Message)
	case errors.Is(err, hub.ErrLimit):
		ae = newErr(http.StatusServiceUnavailable, "limit", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		ae = newErr(http.StatusGatewayTimeout, "timeout", "The operation timed out.").
			withHint("The source may be slow or unreachable. Try again, or test its connection.")
	case errors.Is(err, context.Canceled):
		return
	default:
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		ae = newErr(http.StatusInternalServerError, "internal", "Something went wrong on the server. Details are in the server logs.")
	}
	if ae.Type == "" {
		ae.Type = "about:blank"
	}
	if ae.Title == "" {
		ae.Title = http.StatusText(ae.Status)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(ae.Status)
	_ = json.NewEncoder(w).Encode(ae)
}

func firstField(m map[string]string) string {
	best := ""
	for k := range m {
		if best == "" || k < best {
			best = k
		}
	}
	if best == "" {
		return "Some fields are invalid."
	}
	return m[best]
}

// ---- JSON helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(v)
}

func ok(w http.ResponseWriter, v any) error { return writeJSON(w, http.StatusOK, v) }

func noContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// decode reads a JSON body (max 4 MiB) into dst.
func decode(r *http.Request, dst any) error {
	body := io.LimitReader(r.Body, 4<<20)
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errBadRequest("Request body is empty; expected JSON.")
		}
		return errBadRequest("Invalid JSON: " + err.Error())
	}
	return nil
}

func pageReq(r *http.Request) store.PageReq {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	return store.PageReq{Limit: limit, Cursor: r.URL.Query().Get("cursor")}
}

func queryBool(r *http.Request, key string) *bool {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil
	}
	b := v == "true" || v == "1" || v == "yes"
	return &b
}

// ---- rate limiter ----

type rateLimiter struct {
	mu      sync.Mutex
	windows map[string]*window
	last    time.Time
}

type window struct {
	start time.Time
	n     int
}

func newRateLimiter() *rateLimiter { return &rateLimiter{windows: map[string]*window{}} }

// allow is a fixed one-minute window per key.
func (l *rateLimiter) allow(key string, perMinute int) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.last) > time.Minute {
		for k, w := range l.windows {
			if now.Sub(w.start) > time.Minute {
				delete(l.windows, k)
			}
		}
		l.last = now
	}
	w := l.windows[key]
	if w == nil || now.Sub(w.start) > time.Minute {
		w = &window{start: now}
		l.windows[key] = w
	}
	w.n++
	return w.n <= perMinute
}

// ---- subject cache ----

// subjectCache keeps resolved grants briefly; policy/user changes clear it on every replica.
type subjectCache struct {
	mu sync.Mutex
	m  map[string]cachedSubject
}

type cachedSubject struct {
	sub *authz.Subject
	at  time.Time
}

const subjectTTL = 15 * time.Second

func newSubjectCache() *subjectCache { return &subjectCache{m: map[string]cachedSubject{}} }

func (c *subjectCache) get(id string) *authz.Subject {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[id]; ok && time.Since(e.at) < subjectTTL {
		return e.sub
	}
	return nil
}

func (c *subjectCache) put(id string, sub *authz.Subject) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) > 10000 {
		c.m = map[string]cachedSubject{}
	}
	c.m[id] = cachedSubject{sub: sub, at: time.Now()}
}

func (c *subjectCache) clear() {
	c.mu.Lock()
	c.m = map[string]cachedSubject{}
	c.mu.Unlock()
}

// ---- middleware ----

// withRecover turns panics into 500s instead of killing the connection silently.
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.Log.Error("panic in handler", "path", r.URL.Path, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
				s.fail(w, r, errors.New("panic"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy limits the web UI to its own scripts and connections, so injected
// markup can't run code or send data elsewhere. Styles may be inline (component libraries
// set them); images may be data: URIs (the two-factor QR code).
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; object-src 'none'; " +
	"base-uri 'self'; frame-ancestors 'none'"

// withHeaders sets security headers on every response.
func (s *Server) withHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		if s.Auth.Secure() {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// withAccessLog logs requests at debug (errors at info) without query strings.
func (s *Server) withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r)
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		telemetry.HTTPRequests.WithLabelValues(r.Method, route, strconv.Itoa(sw.status/100)+"xx").Inc()
		telemetry.HTTPDuration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
		lvl := slog.LevelDebug
		if sw.status >= 500 {
			lvl = slog.LevelWarn
		}
		s.Log.Log(r.Context(), lvl, "http", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"ms", time.Since(start).Milliseconds(), "ip", s.clientIP(r))
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack supports the WebSocket upgrade.
func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

// Unwrap lets http.ResponseController and the WebSocket upgrade reach the real writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ---- audit helper ----

func (s *Server) audit(r *http.Request, rc *reqCtx, action, targetType, targetID, targetName, outcome string, details map[string]any) {
	if s.Audit == nil {
		return
	}
	ev := model.AuditEvent{Action: action, TargetType: targetType, TargetID: targetID, TargetName: targetName,
		Outcome: outcome, Details: details, IP: s.clientIP(r)}
	if rc != nil {
		ev.ActorID, ev.ActorEmail = rc.actor()
	}
	s.Audit.Record(ev)
}
