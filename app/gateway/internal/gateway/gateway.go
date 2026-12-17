// Package gateway creates a narrow local storefront REST ingress. Backends
// retain business authorization and receive only the original verified JWT.
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go.opentelemetry.io/otel/propagation"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/text/language"
	"golang.org/x/time/rate"
)

const Audience = "gomall-gateway"

type Config struct {
	Origins      map[string]string
	Issuer       string
	VerifyKey    jwt.Keyfunc
	Burst        int
	PerSecond    float64
	MaxBodyBytes int64
	Timeout      time.Duration
}

type handler struct {
	origins   map[string]url.URL
	key       jwt.Keyfunc
	parser    *jwt.Parser
	clients   *http.Client
	global    *rate.Limiter
	customers customerBudget
	inflight  chan struct{}
	maxBody   int64
}

type customerBudget struct {
	mu        sync.Mutex
	subjects  map[string]subjectBudget
	lastSweep time.Time
}

type subjectBudget struct {
	limit *rate.Limiter
	used  time.Time
}

func (c *customerBudget) allow(subject string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.lastSweep) > time.Minute {
		for k, budget := range c.subjects {
			if now.Sub(budget.used) > 10*time.Minute {
				delete(c.subjects, k)
			}
		}
		c.lastSweep = now
	}
	bucket, ok := c.subjects[subject]
	if !ok {
		if len(c.subjects) >= 4096 {
			return false
		}
		bucket.limit = rate.NewLimiter(2, 15)
	}
	bucket.used = now
	c.subjects[subject] = bucket
	return bucket.limit.AllowN(now, 1)
}

func New(c Config) (http.Handler, error) {
	if c.Issuer == "" || c.VerifyKey == nil {
		return nil, errors.New("gateway requires JWT issuer and verification key")
	}
	if c.Burst == 0 {
		c.Burst = 40
	}
	if c.PerSecond == 0 {
		c.PerSecond = 10
	}
	if c.MaxBodyBytes == 0 {
		c.MaxBodyBytes = 128 << 10
	}
	if c.Timeout == 0 {
		c.Timeout = 5 * time.Second
	}
	if c.Burst < 1 || c.PerSecond <= 0 || math.IsNaN(c.PerSecond) || math.IsInf(c.PerSecond, 0) || c.MaxBodyBytes < 1 || c.MaxBodyBytes > 1<<20 || c.Timeout < 0 || c.Timeout > 15*time.Second {
		return nil, errors.New("invalid gateway limits")
	}
	origins := make(map[string]url.URL, len(c.Origins))
	for key, raw := range c.Origins {
		if raw == "" {
			continue
		}
		if !slices.ContainsFunc(v1, func(r route) bool { return r.upstream == key }) {
			return nil, errors.New("unknown gateway origin name")
		}
		dest, err := LocalOrigin(raw)
		if err != nil {
			return nil, err
		}
		origins[key] = *dest
	}
	if len(origins) == 0 {
		return nil, errors.New("no gateway origins configured")
	}
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second, KeepAlive: 15 * time.Second}).DialContext,
		DisableCompression: true, MaxIdleConns: 32, MaxIdleConnsPerHost: 16, MaxConnsPerHost: 24, IdleConnTimeout: 30 * time.Second,
		ResponseHeaderTimeout: c.Timeout, MaxResponseHeaderBytes: 32 << 10}
	return &handler{
		origins: origins, key: c.VerifyKey, parser: jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithExpirationRequired(), jwt.WithIssuer(c.Issuer), jwt.WithAudience(Audience)),
		global: rate.NewLimiter(rate.Limit(c.PerSecond), c.Burst), customers: customerBudget{subjects: make(map[string]subjectBudget)}, inflight: make(chan struct{}, 24),
		clients: &http.Client{Transport: tr, Timeout: c.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		maxBody: c.MaxBodyBytes,
	}, nil
}

// LocalOrigin intentionally accepts only a numeric loopback HTTP origin with
// an explicit port. No proxy environment, DNS resolution or redirect is used.
func LocalOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Path != "" || u.RawPath != "" || u.Fragment != "" || strings.Contains(raw, "#") ||
		!net.ParseIP(u.Hostname()).IsLoopback() {
		return nil, errors.New("gateway origins must be numeric loopback HTTP with no path, query or credentials")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("gateway origin requires a valid explicit port")
	}
	return u, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == "GET" && r.URL.Path == "/healthz" && r.URL.RawPath == "" && !r.URL.IsAbs() && r.URL.RawQuery == "" && r.ContentLength == 0 {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
		return
	}
	now := time.Now()
	if !h.global.AllowN(now, 1) {
		tooMany(w)
		return
	}
	e, ok := match(r)
	if !ok {
		reject(w, 404, "NOT_FOUND")
		return
	}
	target, ok := h.origins[e.upstream]
	if !ok {
		reject(w, 404, "NOT_FOUND")
		return
	}
	// Bound concurrent backend I/O for both anonymous and signed traffic.
	select {
	case h.inflight <- struct{}{}:
		defer func() { <-h.inflight }()
	default:
		tooMany(w)
		return
	}
	auth := ""
	if e.auth {
		vals := r.Header.Values("Authorization")
		if len(vals) != 1 || len(vals[0]) > 8192 {
			unauthorized(w)
			return
		}
		raw, ok := strings.CutPrefix(vals[0], "Bearer ")
		if !ok || raw == "" {
			unauthorized(w)
			return
		}
		var claims jwt.RegisteredClaims
		signed, err := h.parser.ParseWithClaims(raw, &claims, h.key)
		if err != nil || !signed.Valid || strings.TrimSpace(claims.Subject) == "" || len(claims.Subject) > 128 {
			unauthorized(w)
			return
		}
		if !h.customers.allow(claims.Subject, now) {
			tooMany(w)
			return
		}
		auth = vals[0]
	}
	params, ok := query(r.URL.RawQuery, e.query)
	if !ok {
		reject(w, 400, "INVALID_QUERY")
		return
	}
	var body []byte
	hasJSON := e.requiresBody || e.optionalBody && (r.ContentLength != 0 || len(r.TransferEncoding) != 0)
	if hasJSON {
		content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || content != "application/json" || r.Header.Get("Content-Encoding") != "" {
			reject(w, 415, "JSON_REQUIRED")
			return
		}
		if r.ContentLength > h.maxBody {
			reject(w, 413, "BODY_TOO_LARGE")
			return
		}
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, h.maxBody))
		var large *http.MaxBytesError
		switch {
		case errors.As(err, &large):
			reject(w, 413, "BODY_TOO_LARGE")
			return
		case err != nil || !json.Valid(body) || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")):
			reject(w, 400, "INVALID_JSON")
			return
		}
	} else if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		reject(w, 400, "BODY_NOT_ALLOWED")
		return
	}
	target.Path = r.URL.Path
	target.RawQuery = params
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		reject(w, 400, "INVALID_REQUEST")
		return
	}
	if e.idempotency {
		vals := r.Header.Values("Idempotency-Key")
		if len(vals) != 1 || !validUUID(vals[0]) {
			reject(w, 400, "IDEMPOTENCY_KEY_REQUIRED")
			return
		}
		req.Header.Set("Idempotency-Key", vals[0])
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if hasJSON || e.optionalBody {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", locale(r.Header.Get("Accept-Language")))
	req.Header.Set("User-Agent", "gomall-gateway/v1")
	// Carry derived context, not arbitrary forwarding headers.
	(propagation.TraceContext{}).Inject(req.Context(), propagation.HeaderCarrier(req.Header))

	h.proxy(w, req)
}

func (h *handler) proxy(w http.ResponseWriter, r *http.Request) {
	resp, err := h.clients.Do(r)
	if err != nil {
		upstreamError(w, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.StatusCode >= 500 {
		if resp.StatusCode == http.StatusGatewayTimeout {
			reject(w, 504, "UPSTREAM_TIMEOUT")
		} else {
			reject(w, 502, "UPSTREAM_UNAVAILABLE")
		}
		return
	}
	const maxResponse = 2 << 20
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		upstreamError(w, err)
		return
	}
	if len(payload) > maxResponse {
		reject(w, 502, "UPSTREAM_RESPONSE_INVALID")
		return
	}
	if len(payload) > 0 {
		content, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if err != nil || content != "application/json" || !json.Valid(payload) {
			if resp.StatusCode >= 400 {
				reject(w, resp.StatusCode, "UPSTREAM_REJECTED")
				return
			}
			reject(w, 502, "UPSTREAM_RESPONSE_INVALID")
			return
		}
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(payload)
}

func upstreamError(w http.ResponseWriter, err error) {
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) && netErr.Timeout() {
		reject(w, 504, "UPSTREAM_TIMEOUT")
		return
	}
	reject(w, 502, "UPSTREAM_UNAVAILABLE")
}

func query(raw, allow string) (string, bool) {
	if len(raw) > 2048 {
		return "", false
	}
	parsed, err := url.ParseQuery(raw)
	if err != nil || len(parsed) > 12 {
		return "", false
	}
	permitted := strings.Fields(allow)
	seen := map[string]bool{}
	for k, v := range parsed {
		if len(v) != 1 || !slices.Contains(permitted, k) || len(v[0]) > 512 || strings.ContainsAny(v[0], "\x00\r\n") {
			return "", false
		}
		canonical := strings.ToLower(strings.ReplaceAll(k, "_", ""))
		if seen[canonical] {
			return "", false
		}
		seen[canonical] = true
	}
	return parsed.Encode(), true
}

func locale(header string) string {
	if len(header) <= 256 {
		langs, _, _ := language.ParseAcceptLanguage(header)
		for _, lang := range langs {
			base, _ := lang.Base()
			if base.String() == "vi" {
				return "vi"
			}
			if base.String() == "en" {
				return "en"
			}
		}
	}
	return "en"
}
func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="gomall"`)
	reject(w, 401, "AUTHENTICATION_REQUIRED")
}
func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "1")
	reject(w, 429, "RATE_LIMITED")
}
func reject(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"reason": reason})
}
