package proxy

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/config"
	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
)

// FailoverAction specifies the failover decision reached by the FailoverEngine.
type FailoverAction int

const (
	// ActionNone indicates no failover action was taken (e.g. invalid account or no-op).
	ActionNone FailoverAction = iota

	// ActionFallbackSecondary indicates that the request should be rewritten to the secondary
	// model tier and replayed on the SAME active account.
	ActionFallbackSecondary

	// ActionRotateAccount indicates that intra-account tiers are exhausted (or fallback is disabled),
	// and the proxy must switch to the next available account in the pool, resetting the target
	// model back to the primary model tier.
	ActionRotateAccount
)

// String returns a canonical string representation of FailoverAction.
func (a FailoverAction) String() string {
	switch a {
	case ActionNone:
		return "ActionNone"
	case ActionFallbackSecondary:
		return "ActionFallbackSecondary"
	case ActionRotateAccount:
		return "ActionRotateAccount"
	default:
		return fmt.Sprintf("FailoverAction(%d)", a)
	}
}

// IsExhaustionResponse checks whether an HTTP status code and response body
// indicate quota exhaustion (HTTP 429 Too Many Requests or HTTP 403 RESOURCE_EXHAUSTED).
func IsExhaustionResponse(statusCode int, body []byte) bool {
	if statusCode == http.StatusTooManyRequests {
		return true
	}
	if statusCode == http.StatusForbidden && len(body) > 0 {
		return bytes.Contains(body, []byte("RESOURCE_EXHAUSTED")) ||
			bytes.Contains(body, []byte("RATE_LIMIT_EXCEEDED")) ||
			bytes.Contains(body, []byte("QuotaFailure"))
	}
	return false
}

// cachedQuotaBucket represents a normalized in-memory quota bucket snapshot.
type cachedQuotaBucket struct {
	category          ModelCategory
	bucketIDLower     string
	displayNameLower  string
	modelNameLower    string
	hasPro            bool
	hasFlash          bool
	remainingFraction float64
	remainingAmount   int64
	resetTime         time.Time
}

func (c *cachedQuotaBucket) isExhausted() bool {
	return c.remainingFraction <= 0.0 || (c.remainingAmount == 0 && c.remainingFraction < 0.05)
}

func (c *cachedQuotaBucket) hasReset(now time.Time) bool {
	return !c.resetTime.IsZero() && (now.After(c.resetTime) || now.Equal(c.resetTime))
}

// accountFallbackState tracks the intra-account model exhaustion state for an account.
type accountFallbackState struct {
	primaryExhausted   bool
	primaryResetTime   time.Time
	secondaryExhausted bool
	lastFallback       time.Time
	fallbackLogged     bool
}

const defaultExhaustionPollCooldown = 10 * time.Second

// FailoverOption provides functional options to configure FailoverEngine.
type FailoverOption func(*FailoverEngine)

// WithExhaustionPoller configures a callback invoked asynchronously (and debounced per account)
// when an account receives HTTP 429 / RESOURCE_EXHAUSTED so real 5h/weekly buckets are polled.
func WithExhaustionPoller(fn func(ctx context.Context, accountID string)) FailoverOption {
	return func(f *FailoverEngine) {
		f.SetExhaustionPoller(fn)
	}
}

// WithQuotaRepository configures the QuotaRepository for bucket inspection.
func WithQuotaRepository(repo domain.QuotaRepository) FailoverOption {
	return func(f *FailoverEngine) {
		f.quotaRepo = repo
	}
}

// WithModelFallback configures the model fallback primary, secondary, and enabled flag.
func WithModelFallback(primary, secondary string, enabled bool) FailoverOption {
	return func(f *FailoverEngine) {
		f.updateFallbackFieldsLocked(primary, secondary, enabled)
	}
}

// WithFallbackStrategy sets the initial failover strategy.
func WithFallbackStrategy(strategy string) FailoverOption {
	return func(f *FailoverEngine) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strategy != "" {
			f.fallbackStrategy = strategy
		}
	}
}

// FailoverEngine coordinates quota exhaustion detection, intra-account model fallback,
// and atomic active account failover rotation with anti-stampede concurrency protection.
type FailoverEngine struct {
	accountRepo              domain.AccountRepository
	quotaRepo                domain.QuotaRepository
	eventBroadcaster         domain.EventBroadcaster
	eventRepo                domain.EventRepository
	modelPrimary             string
	modelSecondary           string
	fallbackSecondaryEnabled bool
	fallbackStrategy         string

	// Pre-computed normalized fields to ensure 0 allocations on hot path
	normPrimary       string
	normSecondary     string
	primaryLower      string
	secondaryLower    string
	primaryCat        ModelCategory
	secondaryCat      ModelCategory
	primaryHasPro     bool
	primaryHasFlash   bool
	secondaryHasPro   bool
	secondaryHasFlash bool

	mu            sync.RWMutex
	accountStates map[string]*accountFallbackState
	quotaCache    map[string][]cachedQuotaBucket

	pollMu                 sync.Mutex
	exhaustionPoller       func(ctx context.Context, accountID string)
	exhaustionPollCooldown time.Duration
	lastExhaustionPoll     map[string]time.Time
}

// NewFailoverEngine constructs a new FailoverEngine with optional functional configuration options.
func NewFailoverEngine(
	accountRepo domain.AccountRepository,
	eventBroadcaster domain.EventBroadcaster,
	eventRepo domain.EventRepository,
	opts ...FailoverOption,
) *FailoverEngine {
	f := &FailoverEngine{
		accountRepo:              accountRepo,
		eventBroadcaster:         eventBroadcaster,
		eventRepo:                eventRepo,
		modelPrimary:             config.DefaultModelPrimary,
		modelSecondary:           config.DefaultModelSecondary,
		fallbackSecondaryEnabled: false,
		fallbackStrategy:         config.DefaultFallbackStrategy,
		accountStates:            make(map[string]*accountFallbackState),
		quotaCache:               make(map[string][]cachedQuotaBucket),
		exhaustionPollCooldown:   defaultExhaustionPollCooldown,
		lastExhaustionPoll:       make(map[string]time.Time),
	}
	f.updateFallbackFieldsLocked(config.DefaultModelPrimary, config.DefaultModelSecondary, false)

	for _, opt := range opts {
		opt(f)
	}
	return f
}

// SetExhaustionPoller configures or updates the async per-account poll callback triggered on 429 exhaustion.
func (f *FailoverEngine) SetExhaustionPoller(fn func(ctx context.Context, accountID string)) {
	f.pollMu.Lock()
	defer f.pollMu.Unlock()
	f.exhaustionPoller = fn
}

func (f *FailoverEngine) triggerExhaustionPoll(accountID string) {
	if accountID == "" {
		return
	}
	f.pollMu.Lock()
	fn := f.exhaustionPoller
	if fn == nil {
		f.pollMu.Unlock()
		return
	}
	cooldown := f.exhaustionPollCooldown
	if cooldown <= 0 {
		cooldown = defaultExhaustionPollCooldown
	}
	now := time.Now()
	if last, ok := f.lastExhaustionPoll[accountID]; ok && now.Sub(last) < cooldown {
		f.pollMu.Unlock()
		return
	}
	f.lastExhaustionPoll[accountID] = now
	f.pollMu.Unlock()

	go func(id string, pollFn func(context.Context, string)) {
		pollCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pollFn(pollCtx, id)
	}(accountID, fn)
}

// SetFallbackStrategy updates the failover strategy dynamically, accepting only
// pool_first or account_first. Invalid values are ignored.
func (f *FailoverEngine) SetFallbackStrategy(strategy string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	clean := strings.TrimSpace(strategy)
	if clean == config.FallbackStrategyPoolFirst || clean == config.FallbackStrategyAccountFirst {
		f.fallbackStrategy = clean
	}
}

// FallbackStrategy returns the current fallback strategy under read lock.
func (f *FailoverEngine) FallbackStrategy() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.fallbackStrategy == "" {
		return config.DefaultFallbackStrategy
	}
	return f.fallbackStrategy
}

func (f *FailoverEngine) updateFallbackFieldsLocked(primary, secondary string, enabled bool) {
	if p := strings.TrimSpace(primary); p != "" {
		f.modelPrimary = p
	}
	if s := strings.TrimSpace(secondary); s != "" {
		f.modelSecondary = s
	}
	f.fallbackSecondaryEnabled = enabled

	f.normPrimary = NormalizeModelName(f.modelPrimary)
	f.normSecondary = NormalizeModelName(f.modelSecondary)
	f.primaryLower = strings.ToLower(f.normPrimary)
	f.secondaryLower = strings.ToLower(f.normSecondary)
	f.primaryCat = CategorizeModel(f.normPrimary)
	f.secondaryCat = CategorizeModel(f.normSecondary)
	f.primaryHasPro = strings.Contains(f.primaryLower, "pro")
	f.primaryHasFlash = strings.Contains(f.primaryLower, "flash")
	f.secondaryHasPro = strings.Contains(f.secondaryLower, "pro")
	f.secondaryHasFlash = strings.Contains(f.secondaryLower, "flash")
}

// SetFallbackConfig dynamically updates the fallback configuration in a thread-safe manner.
func (f *FailoverEngine) SetFallbackConfig(primary, secondary string, enabled bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateFallbackFieldsLocked(primary, secondary, enabled)
}

// SetQuotaRepository dynamically updates the quota repository.
func (f *FailoverEngine) SetQuotaRepository(repo domain.QuotaRepository) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quotaRepo = repo
}

// ResetAccountState clears cached exhaustion flags and fallback state for the given account.
func (f *FailoverEngine) ResetAccountState(accountID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.accountStates, accountID)
	delete(f.quotaCache, accountID)
}

// ResetAllStates clears all cached account fallback and exhaustion states.
func (f *FailoverEngine) ResetAllStates() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accountStates = make(map[string]*accountFallbackState)
	f.quotaCache = make(map[string][]cachedQuotaBucket)
}

// UpdateQuotaCache populates or updates in-memory quota buckets for an account.
// Accepts either []*domain.QuotaBucket or []domain.QuotaBucket.
// If fresh buckets show that primary or secondary model quota is restored,
// corresponding in-memory exhaustion flags are automatically cleared.
func (f *FailoverEngine) UpdateQuotaCache(accountID string, buckets any) {
	if accountID == "" || buckets == nil {
		return
	}
	var ptrs []*domain.QuotaBucket
	switch b := buckets.(type) {
	case []*domain.QuotaBucket:
		ptrs = b
	case []domain.QuotaBucket:
		ptrs = make([]*domain.QuotaBucket, len(b))
		for i := range b {
			ptrs[i] = &b[i]
		}
	default:
		return
	}

	cached := make([]cachedQuotaBucket, 0, len(ptrs))
	for _, b := range ptrs {
		if b == nil {
			continue
		}
		cat := CategorizeModel(b.BucketID)
		if cat == CategoryUnknown {
			cat = CategorizeModel(b.DisplayName)
		}
		if cat == CategoryUnknown {
			if MatchesBucket(b, CategoryClaudeGPT) {
				cat = CategoryClaudeGPT
			} else if MatchesBucket(b, CategoryGemini) {
				cat = CategoryGemini
			}
		}

		bidLower := strings.ToLower(b.BucketID)
		dnameLower := strings.ToLower(b.DisplayName)
		cleanModel := strings.ToLower(NormalizeModelName(b.BucketID))
		hasPro := strings.Contains(bidLower, "pro") || strings.Contains(dnameLower, "pro")
		hasFlash := strings.Contains(bidLower, "flash") || strings.Contains(dnameLower, "flash")

		cached = append(cached, cachedQuotaBucket{
			category:          cat,
			bucketIDLower:     bidLower,
			displayNameLower:  dnameLower,
			modelNameLower:    cleanModel,
			hasPro:            hasPro,
			hasFlash:          hasFlash,
			remainingFraction: b.RemainingFraction,
			remainingAmount:   b.RemainingAmount,
			resetTime:         b.ResetTime,
		})
	}

	f.mu.Lock()
	if f.quotaCache == nil {
		f.quotaCache = make(map[string][]cachedQuotaBucket)
	}
	f.quotaCache[accountID] = cached

	if state, exists := f.accountStates[accountID]; exists {
		now := time.Now().UTC()
		if state.primaryExhausted {
			for i := range cached {
				b := &cached[i]
				if f.matchesCachedBucket(b, f.primaryLower, f.primaryCat, f.primaryHasPro, f.primaryHasFlash, f.secondaryLower, f.secondaryCat, f.secondaryHasPro, f.secondaryHasFlash) {
					if !b.isExhausted() || b.hasReset(now) || b.remainingFraction > 0.05 {
						state.primaryExhausted = false
						state.fallbackLogged = false
						break
					}
				}
			}
		}
		if state.secondaryExhausted {
			for i := range cached {
				b := &cached[i]
				if f.matchesCachedBucket(b, f.secondaryLower, f.secondaryCat, f.secondaryHasPro, f.secondaryHasFlash, f.primaryLower, f.primaryCat, f.primaryHasPro, f.primaryHasFlash) {
					if !b.isExhausted() || b.hasReset(now) || b.remainingFraction > 0.05 {
						state.secondaryExhausted = false
						break
					}
				}
			}
		}
	}
	f.mu.Unlock()
}

// ClearQuotaCache empties the in-memory quota cache.
func (f *FailoverEngine) ClearQuotaCache() {
	f.mu.Lock()
	f.quotaCache = make(map[string][]cachedQuotaBucket)
	f.mu.Unlock()
}

// MarkCategoryExhausted records an immediate exhaustion for a category on an account.
func (f *FailoverEngine) MarkCategoryExhausted(accountID string, cat ModelCategory, resetTime time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markCategoryExhaustedLocked(accountID, cat, resetTime)
}

func (f *FailoverEngine) markCategoryExhaustedLocked(accountID string, cat ModelCategory, resetTime time.Time) {
	if accountID == "" || cat == CategoryUnknown {
		return
	}
	if resetTime.IsZero() {
		resetTime = time.Now().UTC().Add(5 * time.Hour)
	}
	if f.quotaCache == nil {
		f.quotaCache = make(map[string][]cachedQuotaBucket)
	}
	buckets := f.quotaCache[accountID]
	updated := false
	for i := range buckets {
		if buckets[i].category == cat {
			buckets[i].remainingFraction = 0.0
			buckets[i].remainingAmount = 0
			buckets[i].resetTime = resetTime
			updated = true
		}
	}
	if !updated {
		f.quotaCache[accountID] = append(buckets, cachedQuotaBucket{
			category:          cat,
			remainingFraction: 0.0,
			remainingAmount:   0,
			resetTime:         resetTime,
		})
	}
}

// MarkModelExhausted records an immediate exhaustion for a specific model on an account.
func (f *FailoverEngine) MarkModelExhausted(accountID string, model string, resetTime time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.markModelExhaustedLocked(accountID, model, resetTime)
}

// EffectiveSecondaryModel returns the configured secondary model under a read lock.
func (f *FailoverEngine) EffectiveSecondaryModel() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.effectiveSecondaryModel()
}

func (f *FailoverEngine) ensureQuotaBucketsPrefetched(ctx context.Context, accountID string) {
	if accountID == "" {
		return
	}
	f.mu.RLock()
	quotaRepo := f.quotaRepo
	cached := f.quotaCache != nil
	_, exists := f.quotaCache[accountID]
	f.mu.RUnlock()
	if quotaRepo == nil || (cached && exists) {
		return
	}

	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dbBuckets, err := quotaRepo.GetByAccountID(qCtx, accountID)
	if err != nil || len(dbBuckets) == 0 {
		f.mu.Lock()
		if f.quotaCache == nil {
			f.quotaCache = make(map[string][]cachedQuotaBucket)
		}
		if _, ok := f.quotaCache[accountID]; !ok {
			f.quotaCache[accountID] = []cachedQuotaBucket{}
		}
		f.mu.Unlock()
		return
	}
	f.UpdateQuotaCache(accountID, dbBuckets)
}

func (f *FailoverEngine) markModelExhaustedLocked(accountID string, model string, resetTime time.Time) {
	if accountID == "" || model == "" {
		return
	}
	if resetTime.IsZero() {
		resetTime = time.Now().UTC().Add(5 * time.Hour)
	}
	if f.quotaCache == nil {
		f.quotaCache = make(map[string][]cachedQuotaBucket)
	}
	buckets := f.quotaCache[accountID]
	norm := NormalizeModelName(model)
	lower := strings.ToLower(norm)
	cat := CategorizeModel(norm)
	hasPro := strings.Contains(lower, "pro")
	hasFlash := strings.Contains(lower, "flash")

	var otherLower string
	var otherCat ModelCategory
	var otherHasPro, otherHasFlash bool
	if f.isPrimaryModelLocked(model) {
		otherLower = f.secondaryLower
		otherCat = f.secondaryCat
		otherHasPro = f.secondaryHasPro
		otherHasFlash = f.secondaryHasFlash
	} else if f.isSecondaryModelLocked(model) {
		otherLower = f.primaryLower
		otherCat = f.primaryCat
		otherHasPro = f.primaryHasPro
		otherHasFlash = f.primaryHasFlash
	}

	updated := false
	for i := range buckets {
		b := &buckets[i]
		if f.matchesCachedBucket(b, lower, cat, hasPro, hasFlash, otherLower, otherCat, otherHasPro, otherHasFlash) {
			b.remainingFraction = 0.0
			b.remainingAmount = 0
			b.resetTime = resetTime
			updated = true
		}
	}
	if !updated {
		f.quotaCache[accountID] = append(buckets, cachedQuotaBucket{
			category:          cat,
			bucketIDLower:     lower,
			displayNameLower:  lower,
			modelNameLower:    lower,
			hasPro:            hasPro,
			hasFlash:          hasFlash,
			remainingFraction: 0.0,
			remainingAmount:   0,
			resetTime:         resetTime,
		})
	}
}

func (f *FailoverEngine) effectivePrimaryModel() string {
	if f.modelPrimary != "" {
		return f.modelPrimary
	}
	return config.DefaultModelPrimary
}

func (f *FailoverEngine) effectiveSecondaryModel() string {
	if f.modelSecondary != "" {
		return f.modelSecondary
	}
	return config.DefaultModelSecondary
}

func (f *FailoverEngine) isPrimaryModelLocked(model string) bool {
	norm := NormalizeModelName(model)
	if norm == "" || f.normPrimary == "" {
		return false
	}
	if strings.EqualFold(norm, f.normPrimary) {
		return true
	}
	cat := CategorizeModel(norm)
	if f.primaryCat != CategoryUnknown && cat != CategoryUnknown && cat != f.primaryCat {
		return false
	}
	lowerNorm := strings.ToLower(norm)
	if f.primaryHasFlash && strings.Contains(lowerNorm, "flash") && !strings.Contains(lowerNorm, "pro") {
		return true
	}
	if f.primaryHasPro && strings.Contains(lowerNorm, "pro") && !strings.Contains(lowerNorm, "flash") {
		return true
	}

	return cat != CategoryUnknown && cat == f.primaryCat && cat != f.secondaryCat
}

func (f *FailoverEngine) isSecondaryModelLocked(model string) bool {
	norm := NormalizeModelName(model)
	if norm == "" || f.normSecondary == "" {
		return false
	}
	if strings.EqualFold(norm, f.normSecondary) {
		return true
	}
	cat := CategorizeModel(norm)
	if f.secondaryCat != CategoryUnknown && cat != CategoryUnknown && cat != f.secondaryCat {
		return false
	}
	lowerNorm := strings.ToLower(norm)
	if f.secondaryHasFlash && strings.Contains(lowerNorm, "flash") && !strings.Contains(lowerNorm, "pro") {
		return true
	}
	if f.secondaryHasPro && strings.Contains(lowerNorm, "pro") && !strings.Contains(lowerNorm, "flash") {
		return true
	}

	return cat != CategoryUnknown && cat == f.secondaryCat && cat != f.primaryCat
}

func (f *FailoverEngine) matchesCachedBucket(
	b *cachedQuotaBucket,
	targetLower string,
	targetCat ModelCategory,
	targetHasPro bool,
	targetHasFlash bool,
	otherLower string,
	otherCat ModelCategory,
	otherHasPro bool,
	otherHasFlash bool,
) bool {
	if b == nil {
		return false
	}

	targetInBucket := targetLower != "" && (strings.Contains(b.bucketIDLower, targetLower) || strings.Contains(b.displayNameLower, targetLower))
	otherInBucket := otherLower != "" && (strings.Contains(b.bucketIDLower, otherLower) || strings.Contains(b.displayNameLower, otherLower))

	if targetInBucket && !otherInBucket {
		return true
	}
	if otherInBucket && !targetInBucket {
		return false
	}

	if targetHasPro && b.hasPro && !b.hasFlash {
		return true
	}
	if targetHasFlash && b.hasFlash && !b.hasPro {
		return true
	}

	if targetCat != CategoryUnknown && targetCat != otherCat {
		if b.category == targetCat {
			return true
		}
	}

	if b.modelNameLower != "" && targetLower != "" && strings.Contains(b.modelNameLower, targetLower) {
		return true
	}

	return false
}

func (f *FailoverEngine) getAccountBucketsLocked(ctx context.Context, accountID string) []cachedQuotaBucket {
	if accountID == "" {
		return nil
	}
	if f.quotaCache == nil {
		f.quotaCache = make(map[string][]cachedQuotaBucket)
	}
	if buckets, ok := f.quotaCache[accountID]; ok {
		return buckets
	}
	if f.quotaRepo == nil {
		return nil
	}

	qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dbBuckets, err := f.quotaRepo.GetByAccountID(qCtx, accountID)
	if err != nil || len(dbBuckets) == 0 {
		f.quotaCache[accountID] = []cachedQuotaBucket{}
		return nil
	}

	cached := make([]cachedQuotaBucket, 0, len(dbBuckets))
	for _, b := range dbBuckets {
		if b == nil {
			continue
		}
		cat := CategorizeModel(b.BucketID)
		if cat == CategoryUnknown {
			cat = CategorizeModel(b.DisplayName)
		}
		if cat == CategoryUnknown {
			if MatchesBucket(b, CategoryClaudeGPT) {
				cat = CategoryClaudeGPT
			} else if MatchesBucket(b, CategoryGemini) {
				cat = CategoryGemini
			}
		}

		bidLower := strings.ToLower(b.BucketID)
		dnameLower := strings.ToLower(b.DisplayName)
		cleanModel := strings.ToLower(NormalizeModelName(b.BucketID))
		hasPro := strings.Contains(bidLower, "pro") || strings.Contains(dnameLower, "pro")
		hasFlash := strings.Contains(bidLower, "flash") || strings.Contains(dnameLower, "flash")

		cached = append(cached, cachedQuotaBucket{
			category:          cat,
			bucketIDLower:     bidLower,
			displayNameLower:  dnameLower,
			modelNameLower:    cleanModel,
			hasPro:            hasPro,
			hasFlash:          hasFlash,
			remainingFraction: b.RemainingFraction,
			remainingAmount:   b.RemainingAmount,
			resetTime:         b.ResetTime,
		})
	}
	f.quotaCache[accountID] = cached
	return cached
}

func (f *FailoverEngine) hasSecondaryQuotaLocked(ctx context.Context, acc *domain.Account, state *accountFallbackState) bool {
	if state != nil && state.secondaryExhausted {
		return false
	}
	if !f.eligibleForModel(ctx, acc.ID, f.modelSecondary) {
		return false
	}
	buckets := f.getAccountBucketsLocked(ctx, acc.ID)
	if len(buckets) == 0 {
		return true
	}

	now := time.Now().UTC()
	for i := range buckets {
		b := &buckets[i]
		if f.matchesCachedBucket(b, f.secondaryLower, f.secondaryCat, f.secondaryHasPro, f.secondaryHasFlash, f.primaryLower, f.primaryCat, f.primaryHasPro, f.primaryHasFlash) {
			if b.isExhausted() && !b.hasReset(now) {
				return false
			}
		}
	}

	return true
}

// PredictiveCheck evaluates whether an in-flight request should be proactively rewritten
// from the primary model tier to the secondary model tier before dispatching upstream.
// Employs a non-blocking shared read lock for sub-microsecond latency and 0 allocs on cache hit.
func (f *FailoverEngine) PredictiveCheck(
	ctx context.Context,
	acc *domain.Account,
	requestedModel string,
) (shouldRewrite bool, targetModel string, err error) {
	if f == nil {
		return false, requestedModel, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return false, requestedModel, ctx.Err()
	}
	if acc == nil || requestedModel == "" {
		return false, requestedModel, nil
	}

	f.mu.RLock()
	enabled := f.fallbackSecondaryEnabled
	if !enabled {
		f.mu.RUnlock()
		return false, requestedModel, nil
	}

	normPri := f.normPrimary
	normSec := f.normSecondary
	priLower := f.primaryLower
	secLower := f.secondaryLower
	priCat := f.primaryCat
	secCat := f.secondaryCat
	priHasPro := f.primaryHasPro
	priHasFlash := f.primaryHasFlash
	secHasPro := f.secondaryHasPro
	secHasFlash := f.secondaryHasFlash
	modelSec := f.modelSecondary

	normReq := NormalizeModelName(requestedModel)

	// If request already targets secondary, do not rewrite
	if strings.EqualFold(normReq, normSec) {
		f.mu.RUnlock()
		return false, requestedModel, nil
	}

	catReq := CategorizeModel(requestedModel)

	// Fast check if matches primary
	lowerNormReq := strings.ToLower(normReq)
	catReqMatches := priCat == CategoryUnknown || catReq == CategoryUnknown || catReq == priCat
	matchesPrimary := strings.EqualFold(normReq, normPri) ||
		(catReqMatches && priCat != CategoryUnknown && priCat != secCat && catReq == priCat) ||
		(catReqMatches && priHasPro && strings.Contains(lowerNormReq, "pro") && !strings.Contains(lowerNormReq, "flash")) ||
		(catReqMatches && priHasFlash && strings.Contains(lowerNormReq, "flash") && !strings.Contains(lowerNormReq, "pro"))

	if !matchesPrimary {
		f.mu.RUnlock()
		return false, requestedModel, nil
	}

	// Check cache under RLock
	buckets, ok := f.quotaCache[acc.ID]
	state := f.accountStates[acc.ID]
	now := time.Now().UTC()

	cachedPrimaryExhausted := false
	if ok && len(buckets) > 0 {
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, priLower, priCat, priHasPro, priHasFlash, secLower, secCat, secHasPro, secHasFlash) {
				if b.isExhausted() && !b.hasReset(now) {
					cachedPrimaryExhausted = true
					break
				}
			}
		}
	}

	// If cache is missing, or primary was previously exhausted, or in-memory bucket indicates exhaustion,
	// re-query quota buckets from persistence to verify whether upstream quota has been restored.
	quotaRepo := f.quotaRepo
	needDBQuery := (!ok || cachedPrimaryExhausted || (state != nil && state.primaryExhausted)) && quotaRepo != nil
	if needDBQuery {
		f.mu.RUnlock()
		dbBuckets, qErr := quotaRepo.GetByAccountID(ctx, acc.ID)
		if qErr == nil {
			f.UpdateQuotaCache(acc.ID, dbBuckets)
		} else {
			f.mu.Lock()
			if f.quotaCache == nil {
				f.quotaCache = make(map[string][]cachedQuotaBucket)
			}
			if _, ok := f.quotaCache[acc.ID]; !ok {
				f.quotaCache[acc.ID] = []cachedQuotaBucket{}
			}
			f.mu.Unlock()
		}
		f.mu.RLock()
		buckets = f.quotaCache[acc.ID]
		state = f.accountStates[acc.ID]
		now = time.Now().UTC()
	}

	// 1. Check if primary model is exhausted
	primaryExhausted := false
	if state != nil && state.primaryExhausted {
		// If primary reset time has elapsed, clear the exhaustion state
		if !state.primaryResetTime.IsZero() && (now.After(state.primaryResetTime) || now.Equal(state.primaryResetTime)) {
			f.mu.RUnlock()
			f.mu.Lock()
			if st := f.accountStates[acc.ID]; st != nil {
				st.primaryExhausted = false
				st.fallbackLogged = false
			}
			f.mu.Unlock()
			f.mu.RLock()
			buckets = f.quotaCache[acc.ID]
			state = f.accountStates[acc.ID]
		} else {
			primaryExhausted = true
		}
	}

	// Check if in-memory buckets show primary quota is restored or has reset
	if primaryExhausted && len(buckets) > 0 {
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, priLower, priCat, priHasPro, priHasFlash, secLower, secCat, secHasPro, secHasFlash) {
				if !b.isExhausted() || b.hasReset(now) || b.remainingFraction > 0.05 {
					f.mu.RUnlock()
					f.mu.Lock()
					if st := f.accountStates[acc.ID]; st != nil {
						st.primaryExhausted = false
						st.fallbackLogged = false
					}
					f.mu.Unlock()
					f.mu.RLock()
					buckets = f.quotaCache[acc.ID]
					state = f.accountStates[acc.ID]
					primaryExhausted = false
					break
				}
			}
		}
	}

	if !primaryExhausted && len(buckets) > 0 {
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, priLower, priCat, priHasPro, priHasFlash, secLower, secCat, secHasPro, secHasFlash) {
				if b.isExhausted() && !b.hasReset(now) {
					primaryExhausted = true
					break
				}
			}
		}
	}

	if !primaryExhausted {
		f.mu.RUnlock()
		return false, requestedModel, nil
	}

	// 2. Check if secondary model has available quota
	secondaryAvailable := true
	if state != nil && state.secondaryExhausted {
		secondaryAvailable = false
	}
	if secondaryAvailable && len(buckets) > 0 {
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, secLower, secCat, secHasPro, secHasFlash, priLower, priCat, priHasPro, priHasFlash) {
				if b.isExhausted() && !b.hasReset(now) {
					secondaryAvailable = false
					break
				}
			}
		}
	}

	if !secondaryAvailable {
		f.mu.RUnlock()
		return false, requestedModel, nil
	}

	f.mu.RUnlock()
	if !f.eligibleForModel(ctx, acc.ID, modelSec) {
		return false, requestedModel, nil
	}
	f.mu.RLock()
	state = f.accountStates[acc.ID]

	shouldEmitEvent := false
	if state == nil || !state.fallbackLogged {
		f.mu.RUnlock()
		f.mu.Lock()
		st := f.accountStates[acc.ID]
		if st == nil {
			st = &accountFallbackState{
				primaryExhausted: true,
				lastFallback:     time.Now().UTC(),
				fallbackLogged:   true,
			}
			f.accountStates[acc.ID] = st
			shouldEmitEvent = true
		} else if !st.fallbackLogged {
			st.primaryExhausted = true
			st.lastFallback = time.Now().UTC()
			st.fallbackLogged = true
			shouldEmitEvent = true
		}
		f.mu.Unlock()
	} else {
		f.mu.RUnlock()
	}

	// Secondary is available: emit event once per transition if broadcaster/repo present and return rewrite
	if shouldEmitEvent && (f.eventBroadcaster != nil || f.eventRepo != nil) {
		f.emitEvent(&domain.ProxyEvent{
			Type:      domain.EventTypeModelFallback,
			AccountID: acc.ID,
			Message:   fmt.Sprintf("Predictive fallback from %s to %s for account %s", requestedModel, modelSec, acc.Email),
			Details: map[string]any{
				"account_id":      acc.ID,
				"email":           acc.Email,
				"mode":            "predictive",
				"reason":          "predictive_quota",
				"requested_model": requestedModel,
				"target_model":    modelSec,
			},
			Timestamp: time.Now().UTC(),
		})
	}

	return true, modelSec, nil
}

// HandleExhaustion processes reactive HTTP 429 / RESOURCE_EXHAUSTED errors.
// Under mutex serialization and anti-stampede protection, it determines whether to:
// 1. Fall back to secondary tier on the SAME account (ActionFallbackSecondary).
// 2. Rotate to the next available account in the pool (ActionRotateAccount).
// Parallel in-flight requests that were queued behind rotation immediately adopt the new active account.
func (f *FailoverEngine) HandleExhaustion(
	ctx context.Context,
	acc *domain.Account,
	failedModel string,
) (action FailoverAction, targetModel string, nextAcc *domain.Account, err error) {
	if acc == nil {
		return ActionNone, "", nil, domain.ErrAccountNotFound
	}
	if err := ctx.Err(); err != nil {
		return ActionNone, "", nil, err
	}

	// Prefetch quota outside lock so slow I/O doesn't block critical section
	f.ensureQuotaBucketsPrefetched(ctx, acc.ID)

	var eventsToEmit []*domain.ProxyEvent
	var pollAccounts []string
	defer func() {
		for _, ev := range eventsToEmit {
			f.emitEvent(ev)
		}
		for _, id := range pollAccounts {
			f.triggerExhaustionPoll(id)
		}
	}()

	f.mu.Lock()
	defer f.mu.Unlock()

	primary := f.effectivePrimaryModel()
	secondary := f.effectiveSecondaryModel()

	failedCat := CategorizeModel(failedModel)
	if failedCat == CategoryUnknown && failedModel != "" {
		if f.isPrimaryModelLocked(failedModel) {
			failedCat = f.primaryCat
		} else if f.isSecondaryModelLocked(failedModel) {
			failedCat = f.secondaryCat
		}
	}

	isPrimary := f.isPrimaryModelLocked(failedModel)
	isSecondary := f.isSecondaryModelLocked(failedModel)

	normFailedModel := NormalizeModelName(failedModel)
	alreadyMarked := (failedCat != CategoryUnknown && f.isCategoryExhaustedLocked(acc.ID, failedCat)) ||
		(normFailedModel != "" && f.isModelExhaustedLocked(acc.ID, normFailedModel))
	if !alreadyMarked && failedCat == CategoryUnknown {
		if stored, gErr := f.accountRepo.GetByID(ctx, acc.ID); gErr == nil && stored != nil && stored.Status == domain.AccountStatusExhausted {
			alreadyMarked = true
		}
	}

	// 1. Anti-stampede check: Did another concurrent request already rotate away from acc for this category?
	// Only short-circuit if acc is already marked exhausted; otherwise (e.g. a per-model priority pin
	// failing over to a different category owner) we must still record acc's exhaustion and cooldown.
	if alreadyMarked {
		var currentActive *domain.Account
		if failedCat != CategoryUnknown {
			currentActive, err = f.accountRepo.GetActiveForCategory(ctx, failedCat)
		} else {
			currentActive, err = f.accountRepo.GetActive(ctx)
		}
		avail := false
		if err == nil && currentActive != nil && currentActive.ID != acc.ID {
			if failedCat != CategoryUnknown {
				if ca, aErr := f.accountRepo.IsAccountAvailableForCategory(ctx, currentActive.ID, failedCat); aErr == nil {
					avail = ca
				} else {
					avail = currentActive.IsAvailable()
				}
			} else {
				avail = currentActive.IsAvailable()
			}
		}
		target := failedModel
		if f.fallbackSecondaryEnabled && (isPrimary || isSecondary) {
			target = primary
		}
		if avail && f.eligibleForModel(ctx, currentActive.ID, target) {
			return ActionRotateAccount, target, currentActive, nil
		}
	}

	// 2. If fallback is disabled or no model was requested, rotate immediately to next account for this category
	if !f.fallbackSecondaryEnabled || strings.TrimSpace(failedModel) == "" {
		next, rotErr := f.rotateAccountForCategoryLocked(ctx, acc, failedCat, failedModel, &eventsToEmit, &pollAccounts)
		if rotErr != nil {
			return ActionRotateAccount, failedModel, nil, rotErr
		}
		return ActionRotateAccount, failedModel, next, nil
	}

	// 3. Fallback is enabled: check if model belongs to fallback tier
	// If failed model is neither primary nor secondary, it is outside the fallback tier:
	// rotate immediately for this category without mutating primary/secondary fallback state.
	if !isPrimary && !isSecondary {
		next, rotErr := f.rotateAccountForCategoryLocked(ctx, acc, failedCat, failedModel, &eventsToEmit, &pollAccounts)
		if rotErr != nil {
			return ActionRotateAccount, failedModel, nil, rotErr
		}
		return ActionRotateAccount, failedModel, next, nil
	}

	state, exists := f.accountStates[acc.ID]
	if !exists {
		state = &accountFallbackState{}
		f.accountStates[acc.ID] = state
	}

	hasSecondaryQuota := f.hasSecondaryQuotaLocked(ctx, acc, state)
	triedPrimaryRotation := false

	// In pool_first strategy (default), rotate across all accounts that can serve the primary model
	// before degrading model quality.
	if isPrimary && f.fallbackStrategy != config.FallbackStrategyAccountFirst {
		canRotate := true
		if hasSecondaryQuota {
			canRotate = f.hasNextAccountForCategoryLocked(ctx, acc.ID, failedCat, failedModel)
		}
		if canRotate {
			triedPrimaryRotation = true
			next, rotErr := f.rotateAccountForCategoryLocked(ctx, acc, failedCat, failedModel, &eventsToEmit, &pollAccounts)
			if rotErr == nil && next != nil {
				return ActionRotateAccount, primary, next, nil
			}
		}
		// All accounts in pool are exhausted for primary model; proceed to secondary fallback
	}

	// 4. If failedModel was primary and secondary has available quota: intra-account fallback!
	if isPrimary && hasSecondaryQuota {
		wasPrimaryExhausted := state.primaryExhausted
		state.primaryExhausted = true
		state.lastFallback = time.Now().UTC()
		state.fallbackLogged = true

		// Record primary reset time from cached/db buckets or default to 5 minutes
		var resetTime time.Time
		buckets := f.getAccountBucketsLocked(ctx, acc.ID)
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, f.primaryLower, f.primaryCat, f.primaryHasPro, f.primaryHasFlash, f.secondaryLower, f.secondaryCat, f.secondaryHasPro, f.secondaryHasFlash) {
				if !b.resetTime.IsZero() && b.resetTime.After(time.Now().UTC()) {
					resetTime = b.resetTime
					break
				}
			}
		}
		if resetTime.IsZero() {
			resetTime = time.Now().UTC().Add(5 * time.Minute)
		}
		state.primaryResetTime = resetTime

		f.markModelExhaustedLocked(acc.ID, primary, resetTime)
		pollAccounts = append(pollAccounts, acc.ID)

		// Emit EventTypeModelFallback once per transition
		if !wasPrimaryExhausted {
			eventsToEmit = append(eventsToEmit, &domain.ProxyEvent{
				Type:      domain.EventTypeModelFallback,
				AccountID: acc.ID,
				Message:   fmt.Sprintf("Falling back to secondary model %s for account %s after 429 on %s", secondary, acc.Email, failedModel),
				Details: map[string]any{
					"account_id":      acc.ID,
					"email":           acc.Email,
					"failed_model":    failedModel,
					"target_model":    secondary,
					"mode":            "reactive_429",
					"fallback_reason": "reactive_429",
				},
				Timestamp: time.Now().UTC(),
			})
		}

		return ActionFallbackSecondary, secondary, acc, nil
	}

	// 5. If failedModel was secondary OR secondary is also exhausted: total account exhaustion
	state.primaryExhausted = true
	state.secondaryExhausted = true
	var resetTime time.Time
	if state.primaryResetTime.IsZero() || time.Now().UTC().After(state.primaryResetTime) {
		resetTime = time.Now().UTC().Add(5 * time.Minute)
		state.primaryResetTime = resetTime
	} else {
		resetTime = state.primaryResetTime
	}
	if isSecondary {
		var secReset time.Time
		buckets := f.getAccountBucketsLocked(ctx, acc.ID)
		for i := range buckets {
			b := &buckets[i]
			if f.matchesCachedBucket(b, f.secondaryLower, f.secondaryCat, f.secondaryHasPro, f.secondaryHasFlash, f.primaryLower, f.primaryCat, f.primaryHasPro, f.primaryHasFlash) {
				if !b.resetTime.IsZero() && b.resetTime.After(time.Now().UTC()) {
					secReset = b.resetTime
					break
				}
			}
		}
		if secReset.IsZero() {
			secReset = resetTime
		}
		f.markModelExhaustedLocked(acc.ID, secondary, secReset)
	}

	var next *domain.Account
	var rotErr error
	if !triedPrimaryRotation {
		next, rotErr = f.rotateAccountForCategoryLocked(ctx, acc, failedCat, failedModel, &eventsToEmit, &pollAccounts)
	} else {
		rotErr = domain.ErrNoAvailableAccount
	}
	if rotErr != nil {
		if isPrimary {
			secCat := f.secondaryCat
			if secCat == CategoryUnknown {
				secCat = failedCat
			}
			nextSec, secErr := f.rotateAccountForCategoryLocked(ctx, acc, secCat, secondary, &eventsToEmit, &pollAccounts)
			if secErr == nil && nextSec != nil {
				return ActionRotateAccount, secondary, nextSec, nil
			}
		}
		return ActionRotateAccount, primary, nil, rotErr
	}

	return ActionRotateAccount, primary, next, nil
}

func (f *FailoverEngine) hasNextAccountForCategoryLocked(ctx context.Context, excludeID string, cat ModelCategory, modelID string) bool {
	if modelID != "" {
		if next, err := f.accountRepo.GetNextAvailableForModel(ctx, cat, modelID, excludeID); err == nil && next != nil {
			return true
		}
		return false
	}
	if next, err := f.accountRepo.GetNextAvailableForCategory(ctx, cat, excludeID); err == nil && next != nil {
		return true
	}
	return false
}

// IsAccountExhausted reports whether the account is currently marked exhausted in memory
// for the given category or model.
func (f *FailoverEngine) IsAccountExhausted(accountID string, category ModelCategory, model string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if category != CategoryUnknown && f.isCategoryExhaustedLocked(accountID, category) {
		return true
	}
	if norm := NormalizeModelName(model); norm != "" && f.isModelExhaustedLocked(accountID, norm) {
		return true
	}
	return false
}

func (f *FailoverEngine) isCategoryExhaustedLocked(accountID string, cat ModelCategory) bool {
	now := time.Now().UTC()
	for _, b := range f.quotaCache[accountID] {
		if b.category == cat && b.remainingFraction <= 0 && (b.resetTime.IsZero() || b.resetTime.After(now)) {
			return true
		}
	}
	return false
}

func (f *FailoverEngine) isModelExhaustedLocked(accountID string, model string) bool {
	cat := CategorizeModel(NormalizeModelName(model))
	if cat == CategoryUnknown {
		return false
	}
	return f.isCategoryExhaustedLocked(accountID, cat)
}

// RotateAccount handles failover for an account that received HTTP 429 / RESOURCE_EXHAUSTED.
// Retained for backward compatibility and direct rotation invocations.
func (f *FailoverEngine) RotateAccount(ctx context.Context, exhaustedAcc *domain.Account) (*domain.Account, error) {
	return f.RotateAccountForCategory(ctx, exhaustedAcc, CategoryUnknown)
}

// RotateAccountForCategory handles failover for an account on a specific model category.
func (f *FailoverEngine) RotateAccountForCategory(ctx context.Context, exhaustedAcc *domain.Account, category ModelCategory) (*domain.Account, error) {
	if exhaustedAcc == nil {
		return nil, domain.ErrAccountNotFound
	}

	var eventsToEmit []*domain.ProxyEvent
	var pollAccounts []string
	defer func() {
		for _, ev := range eventsToEmit {
			f.emitEvent(ev)
		}
		for _, id := range pollAccounts {
			f.triggerExhaustionPoll(id)
		}
	}()

	f.mu.Lock()
	defer f.mu.Unlock()

	return f.rotateAccountForCategoryLocked(ctx, exhaustedAcc, category, "", &eventsToEmit, &pollAccounts)
}

func (f *FailoverEngine) rotateAccountForCategoryLocked(
	ctx context.Context,
	exhaustedAcc *domain.Account,
	category ModelCategory,
	failedModel string,
	eventsToEmit *[]*domain.ProxyEvent,
	pollAccounts *[]string,
) (*domain.Account, error) {
	emit := func(ev *domain.ProxyEvent) {
		if eventsToEmit != nil {
			*eventsToEmit = append(*eventsToEmit, ev)
		} else {
			f.emitEvent(ev)
		}
	}

	// Category routing mode check: in Solo mode, account rotation for this category is blocked.
	isSoloMode := false
	if category != CategoryUnknown {
		mode, rErr := f.accountRepo.GetCategoryRoutingMode(ctx, category)
		if rErr == nil && mode == domain.RoutingModeSolo {
			isSoloMode = true
		}
	}

	// Model-aware rotation constraint: when the exhaustion was on a specific model,
	// the pool scan must skip accounts that cannot serve the model.
	modelConstrained := strings.TrimSpace(failedModel) != ""
	normModel := NormalizeModelName(failedModel)
	blockRotation := isSoloMode

	alreadyMarked := (category != CategoryUnknown && f.isCategoryExhaustedLocked(exhaustedAcc.ID, category)) ||
		(normModel != "" && f.isModelExhaustedLocked(exhaustedAcc.ID, normModel))

	// 1. Anti-stampede check: reuse the account another concurrent request
	// already rotated to for this category, as long as exhaustedAcc was already marked
	// and currentActive can serve the failed model.
	var target *domain.Account
	var err error
	var currentActive *domain.Account
	var currentActiveAvail bool
	if !blockRotation {
		if category != CategoryUnknown {
			currentActive, err = f.accountRepo.GetActiveForCategory(ctx, category)
		} else {
			currentActive, err = f.accountRepo.GetActive(ctx)
		}
		if err == nil && currentActive != nil && currentActive.ID != exhaustedAcc.ID {
			if category != CategoryUnknown {
				if ca, aErr := f.accountRepo.IsAccountAvailableForCategory(ctx, currentActive.ID, category); aErr == nil {
					currentActiveAvail = ca
				} else {
					currentActiveAvail = currentActive.IsAvailable()
				}
			} else {
				currentActiveAvail = currentActive.IsAvailable()
			}
			if currentActiveAvail && f.eligibleForModel(ctx, currentActive.ID, failedModel) {
				if alreadyMarked {
					delete(f.accountStates, currentActive.ID)
					return currentActive, nil
				}
			} else {
				currentActiveAvail = false
			}
		}
	}

	// 2. Mark the exhausted account in memory and repository
	resetDuration := 5 * time.Hour
	resetTime := time.Now().UTC().Add(resetDuration)
	if category != CategoryUnknown {
		f.markCategoryExhaustedLocked(exhaustedAcc.ID, category, resetTime)
		if failedModel != "" {
			f.markModelExhaustedLocked(exhaustedAcc.ID, failedModel, resetTime)
		}
	}

	if err := f.accountRepo.UpdateStatus(ctx, exhaustedAcc.ID, domain.AccountStatusExhausted); err != nil {
		emit(&domain.ProxyEvent{
			Type:      domain.EventTypeError,
			AccountID: exhaustedAcc.ID,
			Message:   fmt.Sprintf("Failed to update status for exhausted account %s: %v", exhaustedAcc.Email, err),
			Timestamp: time.Now().UTC(),
		})
	}
	if pollAccounts != nil {
		*pollAccounts = append(*pollAccounts, exhaustedAcc.ID)
	}

	// Broadcast EventTypeFailover429
	msg := fmt.Sprintf("Account %s (%s) marked exhausted due to HTTP 429 / RESOURCE_EXHAUSTED", exhaustedAcc.Email, exhaustedAcc.ID)
	details := map[string]any{
		"account_id": exhaustedAcc.ID,
		"email":      exhaustedAcc.Email,
		"reason":     "RESOURCE_EXHAUSTED",
	}
	if category != CategoryUnknown {
		details["category"] = category.String()
	}
	emit(&domain.ProxyEvent{
		Type:      domain.EventTypeFailover429,
		AccountID: exhaustedAcc.ID,
		Message:   msg,
		Details:   details,
		Timestamp: time.Now().UTC(),
	})

	// 3. Find next available account for this category
	if isSoloMode {
		emit(&domain.ProxyEvent{
			Type:      domain.EventTypeQuotaExhausted,
			AccountID: exhaustedAcc.ID,
			Message:   fmt.Sprintf("Category %s is in solo mode; account rotation blocked for %s", category.String(), exhaustedAcc.Email),
			Details: map[string]any{
				"last_account_id": exhaustedAcc.ID,
				"last_email":      exhaustedAcc.Email,
				"category":        category.String(),
				"reason":          "category_locked_to_account",
			},
			Timestamp: time.Now().UTC(),
		})
		return nil, domain.ErrNoAvailableAccount
	}

	if blockRotation {
		emit(&domain.ProxyEvent{
			Type:      domain.EventTypeQuotaExhausted,
			AccountID: exhaustedAcc.ID,
			Message:   fmt.Sprintf("Account rotation blocked by fallback rule (none) for model %s", normModel),
			Details: map[string]any{
				"last_account_id": exhaustedAcc.ID,
				"last_email":      exhaustedAcc.Email,
				"model":           normModel,
				"reason":          "fallback_blocked",
			},
			Timestamp: time.Now().UTC(),
		})
		return nil, domain.ErrNoAvailableAccount
	}

	nextAcc := target
	if nextAcc == nil && currentActiveAvail && currentActive != nil && currentActive.ID != exhaustedAcc.ID {
		nextAcc = currentActive
	}
	if nextAcc == nil {
		if modelConstrained {
			nextAcc, err = f.accountRepo.GetNextAvailableForModel(ctx, category, normModel, exhaustedAcc.ID)
		} else if category != CategoryUnknown {
			nextAcc, err = f.accountRepo.GetNextAvailableForCategory(ctx, category, exhaustedAcc.ID)
		} else {
			nextAcc, err = f.accountRepo.GetNextAvailable(ctx, exhaustedAcc.ID)
		}
	}

	if err != nil || nextAcc == nil {
		// Category (or pool) is completely exhausted, or no account can serve this model
		message := "All accounts in the pool are exhausted"
		details := map[string]any{
			"last_account_id": exhaustedAcc.ID,
			"last_email":      exhaustedAcc.Email,
		}
		if modelConstrained {
			message = fmt.Sprintf("No account in the pool is eligible for model %s after %s exhausted", normModel, exhaustedAcc.Email)
			details["model"] = normModel
			details["reason"] = "no_eligible_account_for_model"
		}
		emit(&domain.ProxyEvent{
			Type:      domain.EventTypeQuotaExhausted,
			AccountID: exhaustedAcc.ID,
			Message:   message,
			Details:   details,
			Timestamp: time.Now().UTC(),
		})
		return nil, domain.ErrNoAvailableAccount
	}

	// 4. Set next account active atomically for this category (only when rotating the category owner)
	if currentActive == nil || currentActive.ID == exhaustedAcc.ID {
		if category != CategoryUnknown {
			if err := f.accountRepo.SetActiveForCategory(ctx, category, nextAcc.ID); err != nil {
				return nil, fmt.Errorf("failed to set active account for category %s to %s: %w", category.String(), nextAcc.ID, err)
			}
		} else {
			if err := f.accountRepo.SetActive(ctx, nextAcc.ID); err != nil {
				return nil, fmt.Errorf("failed to set active account to %s: %w", nextAcc.ID, err)
			}
		}
	}

	// Reset fallback state on the newly activated account
	delete(f.accountStates, nextAcc.ID)

	// Broadcast EventTypeAccountSwitched
	switchDetails := map[string]any{
		"from_account_id": exhaustedAcc.ID,
		"from_email":      exhaustedAcc.Email,
		"to_account_id":   nextAcc.ID,
		"to_email":        nextAcc.Email,
	}
	if category != CategoryUnknown {
		switchDetails["category"] = category.String()
	}
	emit(&domain.ProxyEvent{
		Type:      domain.EventTypeAccountSwitched,
		AccountID: nextAcc.ID,
		Message:   fmt.Sprintf("Rotated active account from %s to %s", exhaustedAcc.Email, nextAcc.Email),
		Details:   switchDetails,
		Timestamp: time.Now().UTC(),
	})

	return nextAcc, nil
}

// eligibleForModel reports whether an account is allowed to serve a model according to
// its per-model routing rules. Empty model identifiers and repository failures fail open
// so a storage hiccup never blocks failover.
func (f *FailoverEngine) eligibleForModel(ctx context.Context, accountID, modelID string) bool {
	if strings.TrimSpace(modelID) == "" {
		return true
	}
	eligible, err := f.accountRepo.IsAccountEligibleForModel(ctx, accountID, NormalizeModelName(modelID))
	if err != nil {
		return true
	}
	return eligible
}

func (f *FailoverEngine) emitEvent(event *domain.ProxyEvent) {
	if f.eventBroadcaster == nil && f.eventRepo == nil {
		return
	}
	if f.eventBroadcaster != nil {
		f.eventBroadcaster.Broadcast(event)
	}
	if f.eventRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = f.eventRepo.Record(ctx, event)
	}
}
