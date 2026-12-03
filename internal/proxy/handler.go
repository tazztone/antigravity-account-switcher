package proxy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/config"
	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
)

const (
	// DefaultTargetURL is the production Google Cloud Code PA endpoint.
	DefaultTargetURL = "https://daily-cloudcode-pa.googleapis.com"
	// DefaultMaxRetries is the default number of failover retry attempts.
	DefaultMaxRetries = 3
	// DefaultTokenMargin is the safety window before actual token expiration.
	DefaultTokenMargin = 60 * time.Second
)

// TokenRefresher defines the contract for refreshing OAuth2 tokens.
type TokenRefresher interface {
	RefreshToken(ctx context.Context, refreshToken string) (accessToken string, expiry time.Time, err error)
}

// TokenRefresherFunc allows a function to satisfy the TokenRefresher interface.
type TokenRefresherFunc func(ctx context.Context, refreshToken string) (string, time.Time, error)

// RefreshToken invokes the underlying function.
func (f TokenRefresherFunc) RefreshToken(ctx context.Context, refreshToken string) (string, time.Time, error) {
	return f(ctx, refreshToken)
}

// Config holds configuration parameters for the reverse proxy.
type Config struct {
	TargetURL         string
	MaxRetries        int
	maxRetriesSet     bool
	MaxBodyBytes      int64
	HTTPClient        *http.Client
	TokenExpiryMargin time.Duration
	TokenRefresher    TokenRefresher
	MetricsRepo       domain.MetricsRepository
	EventBroadcaster  domain.EventBroadcaster
	EventRepo         domain.EventRepository
	FailoverEngine    *FailoverEngine
	ModelListTimeout  time.Duration
}

// Option configures ProxyHandler behavior.
type Option func(*Config)

// WithTokenRefresher injects a TokenRefresher for proactive and reactive token renewal.
func WithTokenRefresher(refresher TokenRefresher) Option {
	return func(c *Config) { c.TokenRefresher = refresher }
}

// WithTargetURL overrides the upstream destination (e.g. for mock server testing).
func WithTargetURL(u string) Option {
	return func(c *Config) { c.TargetURL = u }
}

// WithMaxRetries configures the maximum number of failover retries.
func WithMaxRetries(n int) Option {
	return func(c *Config) {
		c.MaxRetries = n
		c.maxRetriesSet = true
	}
}

// WithMaxBodyBytes configures the in-memory request buffering upper bound.
// If b <= 0, it falls back to DefaultMaxBodyBytes.
func WithMaxBodyBytes(b int64) Option {
	return func(c *Config) {
		if b <= 0 {
			c.MaxBodyBytes = DefaultMaxBodyBytes
		} else {
			c.MaxBodyBytes = b
		}
	}
}

// WithHTTPClient provides a custom *http.Client for upstream communication.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Config) { c.HTTPClient = client }
}

// WithTokenExpiryMargin sets the safety margin for token expiration checks.
func WithTokenExpiryMargin(margin time.Duration) Option {
	return func(c *Config) { c.TokenExpiryMargin = margin }
}

// WithMetricsRepository injects a domain.MetricsRepository for SSE token persistence.
func WithMetricsRepository(repo domain.MetricsRepository) Option {
	return func(c *Config) { c.MetricsRepo = repo }
}

// WithEventBroadcaster injects a domain.EventBroadcaster for real-time telemetry.
func WithEventBroadcaster(broadcaster domain.EventBroadcaster) Option {
	return func(c *Config) { c.EventBroadcaster = broadcaster }
}

// WithEventRepository injects a domain.EventRepository for historical event storage.
func WithEventRepository(repo domain.EventRepository) Option {
	return func(c *Config) { c.EventRepo = repo }
}

// WithFailoverEngine injects a pre-configured FailoverEngine.
func WithFailoverEngine(engine *FailoverEngine) Option {
	return func(c *Config) { c.FailoverEngine = engine }
}

// WithModelListTimeout sets the per-account timeout of the union model list fan-out.
func WithModelListTimeout(d time.Duration) Option {
	return func(c *Config) { c.ModelListTimeout = d }
}

// Broadcaster implements domain.EventBroadcaster in memory for real-time subscribers.
type Broadcaster struct {
	mu          sync.RWMutex
	subscribers map[chan *domain.ProxyEvent]struct{}
	bufferSize  int
}

// NewBroadcaster constructs a thread-safe in-memory EventBroadcaster.
func NewBroadcaster(bufferSize int) *Broadcaster {
	if bufferSize <= 0 {
		bufferSize = 100
	}
	return &Broadcaster{
		subscribers: make(map[chan *domain.ProxyEvent]struct{}),
		bufferSize:  bufferSize,
	}
}

// Broadcast dispatches an event to all subscribers in a non-blocking manner.
func (b *Broadcaster) Broadcast(event *domain.ProxyEvent) {
	if b == nil {
		return
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subscribers {
		select {
		case ch <- event:
		default:
			// Drop on full channel to prevent blocking the proxy pipeline
		}
	}
}

// Subscribe returns a channel of events and an unsubscribe cleanup function.
func (b *Broadcaster) Subscribe() (<-chan *domain.ProxyEvent, func()) {
	ch := make(chan *domain.ProxyEvent, b.bufferSize)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subscribers, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

// ProxyHandler is the reverse proxy engine routing Antigravity 2.0 requests to Google Cloud Code PA.
type ProxyHandler struct {
	cfg              Config
	targetURL        *url.URL
	accountRepo      domain.AccountRepository
	metricsRepo      domain.MetricsRepository
	eventBroadcaster domain.EventBroadcaster
	eventRepo        domain.EventRepository
	failoverEngine   *FailoverEngine
	tokenRefresher   TokenRefresher
	client           *http.Client
	modelListCache   modelListCache
}

// NewProxyHandler creates an initialized ProxyHandler.
func NewProxyHandler(accountRepo domain.AccountRepository, opts ...Option) (*ProxyHandler, error) {
	if accountRepo == nil {
		return nil, errors.New("account repository cannot be nil")
	}

	cfg := Config{
		TargetURL:         DefaultTargetURL,
		MaxRetries:        DefaultMaxRetries,
		MaxBodyBytes:      DefaultMaxBodyBytes,
		TokenExpiryMargin: DefaultTokenMargin,
		ModelListTimeout:  DefaultModelListTimeout,
	}

	for _, opt := range opts {
		opt(&cfg)
	}

	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if cfg.ModelListTimeout <= 0 {
		cfg.ModelListTimeout = DefaultModelListTimeout
	}

	parsedURL, err := url.Parse(cfg.TargetURL)
	if err != nil {
		return nil, fmt.Errorf("invalid target URL %q: %w", cfg.TargetURL, err)
	}

	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 0, // No timeout to allow indefinite SSE streaming
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 20,
				IdleConnTimeout:     90 * time.Second,
			},
		}
	}

	broadcaster := cfg.EventBroadcaster
	if broadcaster == nil {
		broadcaster = NewBroadcaster(100)
	}

	failoverEngine := cfg.FailoverEngine
	if failoverEngine == nil {
		failoverEngine = NewFailoverEngine(accountRepo, broadcaster, cfg.EventRepo)
	}

	return &ProxyHandler{
		cfg:              cfg,
		targetURL:        parsedURL,
		accountRepo:      accountRepo,
		metricsRepo:      cfg.MetricsRepo,
		eventBroadcaster: broadcaster,
		eventRepo:        cfg.EventRepo,
		failoverEngine:   failoverEngine,
		tokenRefresher:   cfg.TokenRefresher,
		client:           client,
	}, nil
}

// TargetURL returns the parsed upstream base URL.
func (h *ProxyHandler) TargetURL() *url.URL {
	return h.targetURL
}

// FailoverEngine returns the underlying failover coordinator.
func (h *ProxyHandler) FailoverEngine() *FailoverEngine {
	return h.failoverEngine
}

// Broadcaster returns the event broadcaster.
func (h *ProxyHandler) Broadcaster() domain.EventBroadcaster {
	return h.eventBroadcaster
}

// emitEvent records the event to the repository (populating event.ID) before broadcasting it.
func (h *ProxyHandler) emitEvent(event *domain.ProxyEvent) {
	if event == nil || (h.eventBroadcaster == nil && h.eventRepo == nil) {
		return
	}
	if h.eventRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = h.eventRepo.Record(ctx, event)
		cancel()
	}
	if h.eventBroadcaster != nil {
		h.eventBroadcaster.Broadcast(event)
	}
}

func (h *ProxyHandler) emitUpstreamError(acc *domain.Account, model, requestPath string, statusCode int, contentEncoding string, body []byte) {
	info := ParseUpstreamError(statusCode, contentEncoding, body)
	if info == nil {
		return
	}
	h.emitEvent(BuildUpstreamErrorEvent(acc, model, requestPath, info))
}

// upstreamURL resolves the Cloud Code PA destination for a request, appending the
// original path to any configured base path and preserving raw path and query.
func (h *ProxyHandler) upstreamURL(r *http.Request, path, query string) url.URL {
	destURL := *h.targetURL
	if destURL.Path == "" || destURL.Path == "/" {
		destURL.Path = path
	} else {
		destURL.Path = strings.TrimRight(destURL.Path, "/") + "/" + strings.TrimLeft(path, "/")
	}
	if r != nil && r.URL != nil {
		destURL.RawPath = r.URL.RawPath
	}
	destURL.RawQuery = query
	return destURL
}

var hopByHopHeaders = map[string]bool{
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailer":             true,
	"trailers":            true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"proxy-connection":    true,
}

func copyRequestHeaders(dst, src http.Header) {
	customHops := make(map[string]bool)
	for _, val := range src["Connection"] {
		for _, token := range strings.Split(val, ",") {
			tok := strings.ToLower(strings.TrimSpace(token))
			if tok != "" {
				customHops[tok] = true
			}
		}
	}

	for k, vv := range src {
		lowerK := strings.ToLower(k)
		if hopByHopHeaders[lowerK] || customHops[lowerK] {
			continue
		}
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

func copyResponseHeaders(dst, src http.Header) {
	customHops := make(map[string]bool)
	for _, val := range src["Connection"] {
		for _, token := range strings.Split(val, ",") {
			tok := strings.ToLower(strings.TrimSpace(token))
			if tok != "" {
				customHops[tok] = true
			}
		}
	}

	for k, vv := range src {
		lowerK := strings.ToLower(k)
		if hopByHopHeaders[lowerK] || customHops[lowerK] {
			continue
		}
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

func setForwardingHeaders(outReq *http.Request, r *http.Request) {
	clientIP := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		clientIP = host
	}

	if prior := r.Header.Get("X-Forwarded-For"); prior != "" {
		outReq.Header.Set("X-Forwarded-For", prior+", "+clientIP)
	} else if clientIP != "" {
		outReq.Header.Set("X-Forwarded-For", clientIP)
	}

	proto := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		proto = "https"
	}
	outReq.Header.Set("X-Forwarded-Proto", proto)

	if r.Host != "" {
		outReq.Header.Set("X-Forwarded-Host", r.Host)
	}
}

func (h *ProxyHandler) handleConnect(w http.ResponseWriter, r *http.Request) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, rw, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	destConn, err := net.DialTimeout("tcp", r.Host, 10*time.Second)
	if err != nil {
		_, _ = clientConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
		_ = clientConn.Close()
		return
	}

	// Send standard RFC 7231 / RFC 9110 response directly to client socket without chunked encoding
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		_ = destConn.Close()
		_ = clientConn.Close()
		return
	}

	// Bidirectional full-duplex tunnel with half-close propagation
	defer destConn.Close()
	defer clientConn.Close()

	if rw != nil && rw.Reader.Buffered() > 0 {
		if _, err := io.CopyN(destConn, rw.Reader, int64(rw.Reader.Buffered())); err != nil {
			return
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(destConn, clientConn)
		if cw, ok := destConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()

	go func() {
		defer wg.Done()
		_, _ = io.Copy(clientConn, destConn)
		if cw, ok := clientConn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	wg.Wait()
}

// rewriteRequestModel rewrites the model in request URL path, query string,
// in-memory buffered body, and transport headers without modifying other parts of the request.
func (h *ProxyHandler) rewriteRequestModel(
	r *http.Request,
	buffered *BufferedRequest,
	targetModel string,
) *BufferedRequest {
	if r == nil || targetModel == "" || buffered == nil {
		return buffered
	}

	newPath := RewriteModelInPath(r.URL.Path, targetModel)
	newQuery := r.URL.RawQuery
	if newQuery != "" {
		newQuery = RewriteModelInQuery(newQuery, targetModel)
	}

	newBodyBytes := buffered.Bytes()
	if len(newBodyBytes) > 0 {
		if rewrittenBody, err := RewriteModelInBody(newBodyBytes, targetModel); err == nil {
			newBodyBytes = rewrittenBody
		}
	}

	newBuffered := &BufferedRequest{Body: newBodyBytes}
	SynchronizeRequest(r, newBodyBytes, newPath, newQuery)
	return newBuffered
}

// resolveEligibleAccount picks the account that must serve a model when the pinned
// account for its category cannot. It honours an explicit per-model fallback target
// first, then scans the pool for an available account where the model is enabled.
//
// It returns nil when the request should stay on currentAcc: the account is already
// eligible, the fallback rule is "none" (block re-routing), or no alternative exists.
// The category pin is deliberately untouched because eligibility is a per-model
// constraint while the pin states the account preference for the whole category.
func (h *ProxyHandler) resolveEligibleAccount(
	ctx context.Context,
	currentAcc *domain.Account,
	category ModelCategory,
	model string,
) (*domain.Account, bool) {
	if h.accountRepo == nil || currentAcc == nil || model == "" {
		return nil, false
	}
	if category != CategoryUnknown {
		mode, _ := h.accountRepo.GetCategoryRoutingMode(ctx, category)
		if mode == domain.RoutingModeSolo {
			return nil, false
		}
	}
	normModel := NormalizeModelName(model)
	eligible, err := h.accountRepo.IsAccountEligibleForModel(ctx, currentAcc.ID, normModel)
	if err != nil || eligible {
		return nil, false
	}

	next, nErr := h.accountRepo.GetNextAvailableForModel(ctx, category, normModel, currentAcc.ID)
	if nErr != nil || next == nil || next.ID == currentAcc.ID {
		return nil, true
	}
	return next, false
}

// applyPredictiveFallback checks whether the incoming request targets an exhausted primary
// model on the active account, and if so, proactively rewrites it to the secondary model.
// Returns the updated BufferedRequest, the effective model name, and whether rewrite occurred.
func (h *ProxyHandler) applyPredictiveFallback(
	ctx context.Context,
	acc *domain.Account,
	r *http.Request,
	buffered *BufferedRequest,
) (*BufferedRequest, string, bool) {
	if h.failoverEngine == nil || acc == nil || r == nil || buffered == nil {
		return buffered, "", false
	}

	reqModel, _, _ := ExtractModelFromRequest(r, buffered.Bytes())
	if reqModel == "" {
		return buffered, "", false
	}

	shouldRewrite, targetModel, err := h.failoverEngine.PredictiveCheck(ctx, acc, reqModel)
	if err != nil || !shouldRewrite || targetModel == "" {
		return buffered, reqModel, false
	}

	newBuffered := h.rewriteRequestModel(r, buffered, targetModel)
	return newBuffered, targetModel, true
}

// syncFallbackConfigFromEnv dynamically reconciles the failover engine's fallback configuration
// with environment variable overrides if they are set (e.g. in E2E tests or runtime reconfigurations).
func (h *ProxyHandler) syncFallbackConfigFromEnv() {
	if h.failoverEngine == nil {
		return
	}
	envFallback := os.Getenv("ANTIGRAVITY_FALLBACK_SECONDARY_ENABLED")
	envPri := os.Getenv("ANTIGRAVITY_MODEL_PRIMARY")
	envSec := os.Getenv("ANTIGRAVITY_MODEL_SECONDARY")
	envStrategy := os.Getenv("ANTIGRAVITY_FALLBACK_STRATEGY")
	if envFallback == "" && envPri == "" && envSec == "" && envStrategy == "" {
		return
	}

	h.failoverEngine.mu.RLock()
	pri := h.failoverEngine.modelPrimary
	sec := h.failoverEngine.modelSecondary
	enabled := h.failoverEngine.fallbackSecondaryEnabled
	strategy := h.failoverEngine.fallbackStrategy
	h.failoverEngine.mu.RUnlock()

	changed := false
	if envPri != "" && strings.TrimSpace(envPri) != "" && strings.TrimSpace(envPri) != pri {
		pri = strings.TrimSpace(envPri)
		changed = true
	}
	if envSec != "" && strings.TrimSpace(envSec) != "" && strings.TrimSpace(envSec) != sec {
		sec = strings.TrimSpace(envSec)
		changed = true
	}
	if envFallback != "" {
		if b, err := config.ParseBool(envFallback); err == nil && b != enabled {
			enabled = b
			changed = true
		}
	}
	if envStrategy != "" && strings.TrimSpace(envStrategy) != "" && strings.TrimSpace(envStrategy) != strategy {
		h.failoverEngine.SetFallbackStrategy(strings.TrimSpace(envStrategy))
	}
	if changed {
		h.failoverEngine.SetFallbackConfig(pri, sec, enabled)
	}
}

// ServeHTTP handles incoming reverse and forward proxy requests, performs request buffering,
// dynamically injects active account Bearer tokens, retries upon HTTP 429 quota exhaustion,
// and streams SSE responses line-by-line while capturing token usage metrics.
func (h *ProxyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Handle HTTP CONNECT tunneling for transparent forward HTTPS proxying
	if r.Method == http.MethodConnect {
		h.handleConnect(w, r)
		return
	}

	// Reconcile fallback configuration with environment variables if set
	h.syncFallbackConfigFromEnv()

	// 1. Buffer request body up to configured limit for zero-error re-readability on failover
	buffered, err := NewBufferedRequestWithLimit(r, h.cfg.MaxBodyBytes)
	if err != nil {
		if errors.Is(err, ErrRequestBodyTooLarge) {
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = w.Write([]byte(`{"error":{"code":413,"message":"request body exceeds maximum allowed size","status":"INVALID_ARGUMENT"}}`))
			return
		}
		http.Error(w, fmt.Sprintf("failed to buffer request body: %v", err), http.StatusBadRequest)
		return
	}

	ctx := r.Context()

	// A request is a reverse proxy request targeting Cloud Code PA if r.URL.Host is empty
	// (relative URI received by the reverse proxy), or if it explicitly targets Cloud Code PA.
	// Only explicit forward proxy requests to other hosts (e.g. speech.googleapis.com
	// or local host-bridge on another port) are handled in pass-through mode.
	isExplicitForwardToOther := r.URL.Host != "" && !strings.Contains(r.URL.Host, "cloudcode")

	isCloudCode := !isExplicitForwardToOther

	// Model catalog requests describe the editor's model picker. Answer them with the
	// union of every pool account's entitlements instead of a single account's.
	if isCloudCode && isModelListRequest(r.URL.Path) && h.serveMergedModelList(w, r, buffered) {
		return
	}

	// 2. Capture original request baseline and model category
	origModel, origCategory, _ := ExtractModelFromRequest(r, buffered.Bytes())
	if origCategory == CategoryUnknown && origModel != "" {
		origCategory = CategorizeModel(origModel)
	}
	origPath := r.URL.Path
	origQuery := r.URL.RawQuery
	origBody := buffered.Bytes()

	currentModel := origModel
	currentPath := origPath
	currentQuery := origQuery
	currentBody := origBody

	var currentAcc *domain.Account
	isPassThrough := false

	if isCloudCode {
		// Tier 1: Check per-model priority pin first (in Pool mode)
		var acc *domain.Account
		var accErr error
		if origModel != "" && origCategory != CategoryUnknown {
			if pinnedAcc, pErr := h.accountRepo.GetActiveForModel(ctx, origModel); pErr == nil && pinnedAcc != nil {
				exhaustedInMem := h.failoverEngine != nil && h.failoverEngine.IsAccountExhausted(pinnedAcc.ID, origCategory, origModel)
				if !exhaustedInMem {
					mode, mErr := h.accountRepo.GetCategoryRoutingMode(ctx, origCategory)
					if mErr == nil && mode == domain.RoutingModeSolo {
						if catAcc, cErr := h.accountRepo.GetActiveForCategory(ctx, origCategory); cErr == nil && catAcc != nil && catAcc.ID == pinnedAcc.ID {
							acc = pinnedAcc
						}
					} else {
						acc = pinnedAcc
					}
				}
			}
		}

		// Tier 2: Resolve active account specifically for that model category
		if acc == nil {
			if origCategory != CategoryUnknown {
				acc, accErr = h.accountRepo.GetActiveForCategory(ctx, origCategory)
			} else {
				// CategoryUnknown (e.g. /v1internal:retrieveUserQuotaSummary or unmodeled endpoints)
				// Prefer active account assigned to primary IDE assistant category (Claude & GPT)
				acc, accErr = h.accountRepo.GetActiveForCategory(ctx, domain.CategoryClaudeGPT)
				if accErr != nil || acc == nil {
					acc, accErr = h.accountRepo.GetActive(ctx)
				}
				if acc != nil && !acc.IsActive {
					if active, gErr := h.accountRepo.GetActive(ctx); gErr != nil || active == nil {
						_ = h.accountRepo.SetActive(ctx, acc.ID)
					}
				}
			}
		}
		if accErr != nil || acc == nil {
			acc, accErr = h.accountRepo.GetActive(ctx)
		}
		if accErr != nil || acc == nil {
			var nextAcc *domain.Account
			var nextErr error
			if origCategory != CategoryUnknown {
				nextAcc, nextErr = h.accountRepo.GetNextAvailableForCategory(ctx, origCategory, "")
			}
			if nextErr != nil || nextAcc == nil {
				nextAcc, nextErr = h.accountRepo.GetNextAvailable(ctx, "")
			}
			if nextErr == nil && nextAcc != nil {
				if origCategory != CategoryUnknown {
					_ = h.accountRepo.SetActiveForCategory(ctx, origCategory, nextAcc.ID)
				} else {
					_ = h.accountRepo.SetActive(ctx, nextAcc.ID)
				}
				currentAcc = nextAcc
			} else {
				// No accounts in pool: if client provided an Authorization header, pass it through;
				// otherwise, return 503 Service Unavailable
				if r.Header.Get("Authorization") != "" {
					isPassThrough = true
				} else {
					w.Header().Set("Content-Type", "application/json; charset=UTF-8")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(`{"error":{"code":503,"message":"no active or available Google account","status":"UNAVAILABLE"}}`))
					return
				}
			}
		} else {
			currentAcc = acc
		}
	} else {
		isPassThrough = true
	}

	// Pre-flight model eligibility check before initial upstream dispatch: when the
	// pinned account cannot serve the requested model (disabled in account_model_rules
	// or never discovered on it), transparently re-route to an eligible account
	// instead of wasting an upstream request.
	if isCloudCode && !isPassThrough && currentAcc != nil && origModel != "" && origCategory != CategoryUnknown {
		if target, blocked := h.resolveEligibleAccount(ctx, currentAcc, origCategory, origModel); blocked {
			if r.Header.Get("Authorization") != "" {
				isPassThrough = true
			} else {
				w.Header().Set("Content-Type", "application/json; charset=UTF-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":{"code":503,"message":"no eligible Google account for requested model","status":"UNAVAILABLE"}}`))
				return
			}
		} else if target != nil {
			currentAcc = target
		}
	}

	// Predictive fallback check before initial upstream dispatch
	if isCloudCode && !isPassThrough && currentAcc != nil && origModel != "" {
		newBuffered, targetModel, rewritten := h.applyPredictiveFallback(ctx, currentAcc, r, buffered)
		if rewritten {
			buffered = newBuffered
			currentModel = targetModel
			currentPath = r.URL.Path
			currentQuery = r.URL.RawQuery
			currentBody = buffered.Bytes()
		}
	}

	// 3. Retry loop: attempt upstream request with failover on 429 / RESOURCE_EXHAUSTED
	var lastRespStatusCode int
	var lastRespHeader http.Header
	var lastErrBody []byte

	maxAttempts := h.cfg.MaxRetries
	if !isPassThrough {
		if !h.cfg.maxRetriesSet {
			totalAccounts := 1
			if accounts, accErr := h.accountRepo.List(ctx); accErr == nil && len(accounts) > 0 {
				totalAccounts = len(accounts)
			}
			tiers := 1
			if h.failoverEngine != nil {
				h.failoverEngine.mu.RLock()
				if h.failoverEngine.fallbackSecondaryEnabled {
					tiers = 2
				}
				h.failoverEngine.mu.RUnlock()
			}
			if dynamicBound := totalAccounts * tiers; dynamicBound > maxAttempts {
				maxAttempts = dynamicBound
			}
		}
		if maxAttempts > 50 {
			maxAttempts = 50
		}
	} else {
		maxAttempts = 0 // Pass-through doesn't rotate accounts
	}

	refreshedAccounts := make(map[string]bool)
	for attempt := 0; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}

		// Proactively refresh access token if expired or near expiration window
		if !isPassThrough && currentAcc != nil {
			currentAcc = h.ensureFreshToken(ctx, currentAcc)
		}

		// Rebuild target URL
		var destURL url.URL
		if isCloudCode {
			destURL = h.upstreamURL(r, currentPath, currentQuery)
		} else {
			destURL = *r.URL
			if destURL.Scheme == "" {
				destURL.Scheme = "http"
			}
			if destURL.Host == "" {
				destURL.Host = r.Host
			}
		}

		outReq, reqErr := http.NewRequestWithContext(ctx, r.Method, destURL.String(), bytes.NewReader(currentBody))
		if reqErr != nil {
			http.Error(w, fmt.Sprintf("failed to create upstream request: %v", reqErr), http.StatusInternalServerError)
			return
		}
		outReq.ContentLength = int64(len(currentBody))
		outReq.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(currentBody)), nil
		}

		// Copy request headers, stripping hop-by-hop
		copyRequestHeaders(outReq.Header, r.Header)
		if len(currentBody) > 0 {
			outReq.Header.Set("Content-Length", strconv.Itoa(len(currentBody)))
		}

		// Retarget Host header
		if isCloudCode {
			outReq.Host = h.targetURL.Host
		} else {
			outReq.Host = destURL.Host
		}

		// Set standard forwarding headers
		setForwardingHeaders(outReq, r)

		// Authorization header handling
		if isPassThrough || currentAcc == nil {
			if clientAuth := r.Header.Get("Authorization"); clientAuth != "" {
				outReq.Header.Set("Authorization", clientAuth)
			}
		} else {
			outReq.Header.Set("Authorization", "Bearer "+currentAcc.AccessToken)
		}

		// Check if request expects SSE streaming
		isSSE := strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") ||
			r.URL.Query().Get("alt") == "sse" ||
			strings.Contains(currentPath, "streamGenerateContent")
		if isSSE {
			// Disable upstream gzip compression so SSE data lines can be intercepted in plaintext in real-time
			outReq.Header.Set("Accept-Encoding", "identity")
		}

		// Send upstream
		resp, doErr := h.client.Do(outReq)
		if doErr != nil {
			if ctx.Err() != nil {
				return // Client disconnected
			}
			http.Error(w, fmt.Sprintf("upstream gateway error: %v", doErr), http.StatusBadGateway)
			return
		}

		// Check for expired/invalid credentials: HTTP 401 Unauthorized
		if !isPassThrough && currentAcc != nil && resp.StatusCode == http.StatusUnauthorized && h.tokenRefresher != nil && currentAcc.RefreshToken != "" && !refreshedAccounts[currentAcc.ID] {
			refreshedAccounts[currentAcc.ID] = true
			newAccess, newExpiry, refErr := h.tokenRefresher.RefreshToken(ctx, currentAcc.RefreshToken)
			if refErr == nil && newAccess != "" {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512*1024))
				_ = resp.Body.Close()
				_ = h.accountRepo.UpdateToken(ctx, currentAcc.ID, newAccess, newExpiry)
				accCopy := *currentAcc
				accCopy.AccessToken = newAccess
				accCopy.TokenExpiry = newExpiry
				currentAcc = &accCopy
				continue // Retry upstream request with renewed token
			}
		}

		// Check for quota exhaustion: HTTP 429 or HTTP 403 with RESOURCE_EXHAUSTED
		if !isPassThrough && currentAcc != nil {
			var bodyBytes []byte
			isExhausted := false

			if resp.StatusCode == http.StatusTooManyRequests {
				bodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				isExhausted = true
			} else if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusNotFound {
				bodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				isThoughtSigErr := bytes.Contains(bodyBytes, []byte("Corrupted thought signature")) ||
					bytes.Contains(bodyBytes, []byte("thought_signature")) ||
					bytes.Contains(bodyBytes, []byte("thoughtSignature")) ||
					bytes.Contains(bodyBytes, []byte("Invalid `signature` in `thinking` block"))

				if isThoughtSigErr && CategorizeModel(currentModel) == CategoryGemini {
					// Attempt in-flight sanitization using skip_thought_signature_validator
					if sanitized, sErr := SanitizeGeminiSignatures(currentBody); sErr == nil && !bytes.Equal(sanitized, currentBody) {
						_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512*1024))
						_ = resp.Body.Close()
						currentBody = sanitized
						buffered = &BufferedRequest{Body: currentBody}
						SynchronizeRequest(r, currentBody, currentPath, currentQuery)
						if h.eventBroadcaster != nil {
							h.eventBroadcaster.Broadcast(&domain.ProxyEvent{
								Type:      domain.EventTypeModelFallback,
								AccountID: currentAcc.ID,
								Message:   fmt.Sprintf("Sanitized thought signatures with skip_thought_signature_validator after 400 error on %s", currentModel),
								Timestamp: time.Now().UTC(),
							})
						}
						continue // Retry upstream with sanitized payload
					}
				}

				// If thought signature error persists or cross-model error occurred, trigger failover/rotation
				if isThoughtSigErr || currentModel != origModel {
					isExhausted = true
				}
				if !isExhausted && len(bodyBytes) > 0 {
					origBody := resp.Body
					resp.Body = struct {
						io.Reader
						io.Closer
					}{
						Reader: io.MultiReader(bytes.NewReader(bodyBytes), origBody),
						Closer: origBody,
					}
				}
			} else if resp.StatusCode == http.StatusForbidden {
				bodyBytes, _ = io.ReadAll(io.LimitReader(resp.Body, 64*1024))
				if IsExhaustionResponse(resp.StatusCode, bodyBytes) {
					isExhausted = true
				} else {
					h.emitUpstreamError(currentAcc, currentModel, currentPath, resp.StatusCode, resp.Header.Get("Content-Encoding"), bodyBytes)
					// Non-quota 403 Forbidden passthrough: stream prefix + rest of body without truncating
					defer resp.Body.Close()
					copyResponseHeaders(w.Header(), resp.Header)
					w.WriteHeader(resp.StatusCode)
					if len(bodyBytes) > 0 {
						_, _ = w.Write(bodyBytes)
					}
					_, _ = io.Copy(w, resp.Body)
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
					return
				}
			}

			if isExhausted {
				lastRespStatusCode = resp.StatusCode
				lastRespHeader = resp.Header.Clone()
				lastErrBody = bodyBytes

				forwardTerminal := func() {
					defer resp.Body.Close()
					copyResponseHeaders(w.Header(), resp.Header)
					w.WriteHeader(resp.StatusCode)
					if len(bodyBytes) > 0 {
						_, _ = w.Write(bodyBytes)
					}
					_, _ = io.Copy(w, resp.Body)
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
				}

				discardAndClose := func() {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512*1024))
					_ = resp.Body.Close()
				}

				if h.failoverEngine != nil {
					action, targetModel, nextAcc, failoverErr := h.failoverEngine.HandleExhaustion(ctx, currentAcc, currentModel)
					if failoverErr != nil || action != ActionNone {
						h.InvalidateModelListCache()
					}
					if failoverErr != nil || nextAcc == nil {
						// Entire account pool is exhausted! Forward upstream 429 response verbatim
						forwardTerminal()
						return
					}

					switch action {
					case ActionFallbackSecondary:
						discardAndClose()
						// Intra-account fallback: rewrite to secondary model on SAME account
						currentModel = targetModel
						currentPath = RewriteModelInPath(origPath, targetModel)
						if origQuery != "" {
							currentQuery = RewriteModelInQuery(origQuery, targetModel)
						} else {
							currentQuery = ""
						}
						currentBody = origBody
						if len(origBody) > 0 {
							if rewritten, rwErr := RewriteModelInBody(origBody, targetModel); rwErr == nil {
								currentBody = rewritten
							}
						}
						buffered = &BufferedRequest{Body: currentBody}
						SynchronizeRequest(r, currentBody, currentPath, currentQuery)
						currentAcc = nextAcc // Same account
						continue

					case ActionRotateAccount:
						discardAndClose()
						// Account rotated: switch to nextAcc
						currentAcc = nextAcc
						targetToUse := origModel
						if targetModel != "" && targetModel != origModel && targetModel == h.failoverEngine.EffectiveSecondaryModel() {
							targetToUse = targetModel
						}
						currentModel = targetToUse
						currentCategory := CategorizeModel(targetToUse)
						currentPath = RewriteModelInPath(origPath, targetToUse)
						if origQuery != "" {
							currentQuery = RewriteModelInQuery(origQuery, targetToUse)
						} else {
							currentQuery = ""
						}
						currentBody = origBody
						if targetToUse != origModel && len(origBody) > 0 {
							if rewritten, rwErr := RewriteModelInBody(origBody, targetToUse); rwErr == nil {
								currentBody = rewritten
							}
						}
						buffered = &BufferedRequest{Body: currentBody}
						SynchronizeRequest(r, currentBody, currentPath, currentQuery)

						// Proactive check on new account
						if origModel != "" {
							if shouldRewrite, tgtModel, pErr := h.failoverEngine.PredictiveCheck(ctx, currentAcc, origModel); pErr == nil && shouldRewrite {
								currentModel = tgtModel
								currentCategory = CategorizeModel(tgtModel)
								currentPath = RewriteModelInPath(origPath, tgtModel)
								if origQuery != "" {
									currentQuery = RewriteModelInQuery(origQuery, tgtModel)
								}
								if len(origBody) > 0 {
									if rewritten, rwErr := RewriteModelInBody(origBody, tgtModel); rwErr == nil {
										currentBody = rewritten
									}
								}
								buffered = &BufferedRequest{Body: currentBody}
								SynchronizeRequest(r, currentBody, currentPath, currentQuery)
							}
						}

						// Post-rotation model eligibility guard
						if isCloudCode && !isPassThrough && currentAcc != nil && currentModel != "" && currentCategory != CategoryUnknown {
							if target, _ := h.resolveEligibleAccount(ctx, currentAcc, currentCategory, currentModel); target != nil {
								currentAcc = target
							}
						}
						continue

					default:
						// ActionNone: return upstream response
						forwardTerminal()
						return
					}
				}
			}
		}

		// Non-exhausted upstream response (e.g. 200 OK, 400, 500)
		if isCloudCode && !isPassThrough && currentAcc != nil && resp.StatusCode >= 400 {
			errPrefix, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			h.emitUpstreamError(currentAcc, currentModel, currentPath, resp.StatusCode, resp.Header.Get("Content-Encoding"), errPrefix)
			origBody := resp.Body
			resp.Body = struct {
				io.Reader
				io.Closer
			}{
				Reader: io.MultiReader(bytes.NewReader(errPrefix), origBody),
				Closer: origBody,
			}
		}

		copyResponseHeaders(w.Header(), resp.Header)

		isRespSSE := isSSE || strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
		if isRespSSE && strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip") {
			w.Header().Del("Content-Encoding")
			w.Header().Del("Content-Length")
		}

		w.WriteHeader(resp.StatusCode)

		var accID string
		if currentAcc != nil {
			accID = currentAcc.ID
		}

		if isRespSSE {
			telemetry := ExtractRequestTelemetry(r.Header, currentBody, currentModel, origModel)
			_ = streamAndInterceptSSE(ctx, w, resp.Body, accID, currentPath, &telemetry, h.metricsRepo, h.eventBroadcaster, h.eventRepo, currentAcc)
			_ = resp.Body.Close()
			return
		}

		// Unary response: capture usageMetadata on Cloud Code generation JSON responses (<=4MB)
		if isCloudCode && !isPassThrough && resp.StatusCode == http.StatusOK &&
			(h.metricsRepo != nil || h.eventBroadcaster != nil) && isGenerationRequestPath(currentPath) {
			const maxUnaryInspectBytes = 4 * 1024 * 1024
			prefix, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUnaryInspectBytes+1))
			if len(prefix) > 0 {
				_, _ = w.Write(prefix)
			}
			if len(prefix) <= maxUnaryInspectBytes && (readErr == nil || errors.Is(readErr, io.EOF)) {
				telemetry := ExtractRequestTelemetry(r.Header, currentBody, currentModel, origModel)
				isGzip := strings.EqualFold(resp.Header.Get("Content-Encoding"), "gzip")
				RecordUnaryResponseUsage(prefix, isGzip, accID, currentPath, &telemetry, h.metricsRepo, h.eventBroadcaster)
			} else {
				_, _ = io.Copy(w, resp.Body)
			}
			_ = resp.Body.Close()
			return
		}

		// Unary response: copy body directly
		_, _ = io.Copy(w, resp.Body)
		_ = resp.Body.Close()
		return
	}

	// Max retries exceeded
	if lastRespStatusCode > 0 {
		if lastRespHeader != nil {
			copyResponseHeaders(w.Header(), lastRespHeader)
			w.Header().Del("Content-Length")
		}
		w.WriteHeader(lastRespStatusCode)
		if len(lastErrBody) > 0 {
			_, _ = w.Write(lastErrBody)
		}
		return
	}

	http.Error(w, "maximum upstream retries exceeded", http.StatusServiceUnavailable)
}

func isGenerationRequestPath(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "generatecontent") ||
		strings.Contains(lower, "streamgeneratecontent") ||
		strings.Contains(lower, "complete") ||
		strings.Contains(lower, "chat")
}
