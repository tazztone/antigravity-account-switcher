package sqlite_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/store/sqlite"
)

func setupTestStore(t *testing.T) (*sqlite.DB, *sqlite.AccountRepository, *sqlite.QuotaRepository, *sqlite.MetricsRepository, *sqlite.EventRepository) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	accRepo := sqlite.NewAccountRepository(db)
	quotaRepo := sqlite.NewQuotaRepository(db)
	metricsRepo := sqlite.NewMetricsRepository(db)
	eventRepo := sqlite.NewEventRepository(db)

	return db, accRepo, quotaRepo, metricsRepo, eventRepo
}

func TestAccountRepository_CRUD(t *testing.T) {
	_, repo, _, _, _ := setupTestStore(t)
	ctx := context.Background()

	// 1. Create account
	acc := &domain.Account{
		ID:           "acc-1",
		Email:        "user1@gmail.com",
		RefreshToken: "rt-12345",
		AccessToken:  "at-12345",
		TokenExpiry:  time.Now().Add(1 * time.Hour).Truncate(time.Second),
		IsActive:     false,
		Status:       domain.AccountStatusActive,
	}
	if err := repo.Create(ctx, acc); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	// 2. Duplicate email should return domain.ErrAccountEmailExists
	dupAcc := &domain.Account{
		ID:           "acc-dup",
		Email:        "user1@gmail.com",
		RefreshToken: "rt-other",
	}
	if err := repo.Create(ctx, dupAcc); !errors.Is(err, domain.ErrAccountEmailExists) {
		t.Fatalf("expected ErrAccountEmailExists, got %v", err)
	}

	// 3. GetByID
	fetched, err := repo.GetByID(ctx, "acc-1")
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if fetched.Email != "user1@gmail.com" {
		t.Errorf("expected email user1@gmail.com, got %s", fetched.Email)
	}
	if fetched.RefreshToken != "rt-12345" {
		t.Errorf("expected refresh token rt-12345, got %s", fetched.RefreshToken)
	}
	if fetched.Status != domain.AccountStatusActive {
		t.Errorf("expected status active, got %s", fetched.Status)
	}
	if fetched.IsActive {
		t.Errorf("expected is_active false, got true")
	}

	// 4. GetByEmail
	byEmail, err := repo.GetByEmail(ctx, "user1@gmail.com")
	if err != nil {
		t.Fatalf("GetByEmail failed: %v", err)
	}
	if byEmail.ID != "acc-1" {
		t.Errorf("expected id acc-1, got %s", byEmail.ID)
	}

	// 5. Non-existent account returns ErrAccountNotFound
	if _, err := repo.GetByID(ctx, "non-existent"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}
	if _, err := repo.GetByEmail(ctx, "nonexistent@gmail.com"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}

	// 6. List accounts
	acc2 := &domain.Account{
		ID:           "acc-2",
		Email:        "user2@gmail.com",
		RefreshToken: "rt-222",
	}
	if err := repo.Create(ctx, acc2); err != nil {
		t.Fatalf("Create acc-2 failed: %v", err)
	}

	list, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(list))
	}
	if list[0].ID != "acc-1" || list[1].ID != "acc-2" {
		t.Errorf("expected accounts in creation order [acc-1, acc-2], got [%s, %s]", list[0].ID, list[1].ID)
	}

	// 7. UpdateStatus
	if err := repo.UpdateStatus(ctx, "acc-1", domain.AccountStatusExhausted); err != nil {
		t.Fatalf("UpdateStatus failed: %v", err)
	}
	updatedAcc, _ := repo.GetByID(ctx, "acc-1")
	if updatedAcc.Status != domain.AccountStatusExhausted {
		t.Errorf("expected status exhausted, got %s", updatedAcc.Status)
	}

	// 8. UpdateToken
	newExpiry := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	if err := repo.UpdateToken(ctx, "acc-1", "at-updated", newExpiry); err != nil {
		t.Fatalf("UpdateToken failed: %v", err)
	}
	tokenAcc, _ := repo.GetByID(ctx, "acc-1")
	if tokenAcc.AccessToken != "at-updated" {
		t.Errorf("expected token at-updated, got %s", tokenAcc.AccessToken)
	}

	// 9. UpdateRefreshToken
	if err := repo.UpdateRefreshToken(ctx, "acc-1", "rt-updated"); err != nil {
		t.Fatalf("UpdateRefreshToken failed: %v", err)
	}
	rtAcc, _ := repo.GetByID(ctx, "acc-1")
	if rtAcc.RefreshToken != "rt-updated" {
		t.Errorf("expected refresh token rt-updated, got %s", rtAcc.RefreshToken)
	}

	// 10. Delete account
	if err := repo.Delete(ctx, "acc-1"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if _, err := repo.GetByID(ctx, "acc-1"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound after delete, got %v", err)
	}
}

func TestAccountRepository_ActiveAndSingleActiveConstraint(t *testing.T) {
	db, repo, _, _, _ := setupTestStore(t)
	ctx := context.Background()

	// Initial check: no active account
	if _, err := repo.GetActive(ctx); !errors.Is(err, domain.ErrNoActiveAccount) {
		t.Fatalf("expected ErrNoActiveAccount initially, got %v", err)
	}

	// Create 2 accounts
	acc1 := &domain.Account{ID: "acc-1", Email: "u1@example.com", RefreshToken: "rt1"}
	acc2 := &domain.Account{ID: "acc-2", Email: "u2@example.com", RefreshToken: "rt2"}
	_ = repo.Create(ctx, acc1)
	_ = repo.Create(ctx, acc2)

	// Set acc-1 active
	if err := repo.SetActive(ctx, "acc-1"); err != nil {
		t.Fatalf("SetActive(acc-1) failed: %v", err)
	}
	active, err := repo.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive failed: %v", err)
	}
	if active.ID != "acc-1" || !active.IsActive {
		t.Errorf("expected active account acc-1, got %+v", active)
	}

	// Switch to acc-2
	if err := repo.SetActive(ctx, "acc-2"); err != nil {
		t.Fatalf("SetActive(acc-2) failed: %v", err)
	}
	active, err = repo.GetActive(ctx)
	if err != nil {
		t.Fatalf("GetActive failed: %v", err)
	}
	if active.ID != "acc-2" || !active.IsActive {
		t.Errorf("expected active account acc-2, got %+v", active)
	}

	// Verify acc-1 is now inactive
	oldActive, err := repo.GetByID(ctx, "acc-1")
	if err != nil {
		t.Fatalf("GetByID(acc-1) failed: %v", err)
	}
	if oldActive.IsActive {
		t.Errorf("expected acc-1 to be inactive, got true")
	}

	// Verify that raw SQL cannot create a second active account (partial unique index constraint)
	_, err = db.ExecContext(ctx, "UPDATE accounts SET is_active = 1 WHERE id = 'acc-1'")
	if err == nil {
		t.Fatal("expected constraint error when trying to force two active accounts, got nil")
	}

	// SetActive on non-existent account returns ErrAccountNotFound
	if err := repo.SetActive(ctx, "non-existent"); !errors.Is(err, domain.ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}
}

func TestAccountRepository_GetNextAvailable_LRU(t *testing.T) {
	_, repo, _, _, _ := setupTestStore(t)
	ctx := context.Background()

	// When pool is empty
	if _, err := repo.GetNextAvailable(ctx, ""); !errors.Is(err, domain.ErrNoAvailableAccount) {
		t.Fatalf("expected ErrNoAvailableAccount on empty pool, got %v", err)
	}

	// Populate 3 accounts with staggered updated_at timestamps
	now := time.Now().UTC()
	accs := []*domain.Account{
		{ID: "acc-1", Email: "u1@example.com", RefreshToken: "rt1", Status: domain.AccountStatusActive, UpdatedAt: now.Add(-30 * time.Minute)},
		{ID: "acc-2", Email: "u2@example.com", RefreshToken: "rt2", Status: domain.AccountStatusActive, UpdatedAt: now.Add(-20 * time.Minute)},
		{ID: "acc-3", Email: "u3@example.com", RefreshToken: "rt3", Status: domain.AccountStatusExhausted, UpdatedAt: now.Add(-40 * time.Minute)}, // Exhausted should be ignored
	}
	for _, acc := range accs {
		if err := repo.Create(ctx, acc); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	// GetNextAvailable excluding "" -> least recently updated active is acc-1
	next, err := repo.GetNextAvailable(ctx, "")
	if err != nil {
		t.Fatalf("GetNextAvailable failed: %v", err)
	}
	if next.ID != "acc-1" {
		t.Errorf("expected acc-1 (oldest updated active), got %s", next.ID)
	}

	// GetNextAvailable excluding "acc-1" -> next active is acc-2
	next, err = repo.GetNextAvailable(ctx, "acc-1")
	if err != nil {
		t.Fatalf("GetNextAvailable(exclude acc-1) failed: %v", err)
	}
	if next.ID != "acc-2" {
		t.Errorf("expected acc-2, got %s", next.ID)
	}

	// When all active accounts are excluded or exhausted
	if _, err := repo.GetNextAvailable(ctx, "acc-1"); err == nil {
		// Mark acc-2 exhausted too
		_ = repo.UpdateStatus(ctx, "acc-2", domain.AccountStatusExhausted)
		if _, err := repo.GetNextAvailable(ctx, "acc-1"); !errors.Is(err, domain.ErrNoAvailableAccount) {
			t.Fatalf("expected ErrNoAvailableAccount when all others exhausted, got %v", err)
		}
	}
}

func TestAccountRepository_CascadeDeletes(t *testing.T) {
	_, accRepo, quotaRepo, metricsRepo, _ := setupTestStore(t)
	ctx := context.Background()

	acc := &domain.Account{ID: "acc-cascade", Email: "cascade@example.com", RefreshToken: "rt"}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Add quota bucket
	err := quotaRepo.UpsertBuckets(ctx, []*domain.QuotaBucket{
		{AccountID: "acc-cascade", BucketID: "daily-quota", Window: domain.QuotaWindowDaily, ResetTime: time.Now().Add(time.Hour)},
	})
	if err != nil {
		t.Fatalf("UpsertBuckets: %v", err)
	}

	// Add token metric
	err = metricsRepo.Record(ctx, &domain.TokenMetric{
		AccountID:    "acc-cascade",
		RequestPath:  "/test",
		PromptTokens: 10,
	})
	if err != nil {
		t.Fatalf("Record: %v", err)
	}

	// Verify child rows exist
	buckets, _ := quotaRepo.GetByAccountID(ctx, "acc-cascade")
	if len(buckets) != 1 {
		t.Fatalf("expected 1 bucket before delete, got %d", len(buckets))
	}
	summary, _ := metricsRepo.GetSummary(ctx, "acc-cascade", "lifetime")
	if summary.TotalPromptTokens != 10 {
		t.Fatalf("expected 10 prompt tokens before delete, got %d", summary.TotalPromptTokens)
	}

	// Delete parent account
	if err := accRepo.Delete(ctx, "acc-cascade"); err != nil {
		t.Fatalf("Delete account: %v", err)
	}

	// Verify child rows were automatically deleted by SQLite ON DELETE CASCADE
	bucketsAfter, _ := quotaRepo.GetByAccountID(ctx, "acc-cascade")
	if len(bucketsAfter) != 0 {
		t.Errorf("expected 0 buckets after cascading delete, got %d", len(bucketsAfter))
	}
	summaryAfter, _ := metricsRepo.GetSummary(ctx, "acc-cascade", "lifetime")
	if summaryAfter.TotalPromptTokens != 0 {
		t.Errorf("expected 0 prompt tokens after cascading delete, got %d", summaryAfter.TotalPromptTokens)
	}
}

func TestConcurrent_MultiGoroutineOperations(t *testing.T) {
	_, accRepo, quotaRepo, metricsRepo, eventRepo := setupTestStore(t)
	ctx := context.Background()

	numAccounts := 5
	for i := 1; i <= numAccounts; i++ {
		err := accRepo.Create(ctx, &domain.Account{
			ID:           fmt.Sprintf("worker-acc-%d", i),
			Email:        fmt.Sprintf("worker%d@example.com", i),
			RefreshToken: fmt.Sprintf("rt-%d", i),
			Status:       domain.AccountStatusActive,
		})
		if err != nil {
			t.Fatalf("Create account: %v", err)
		}
	}
	_ = accRepo.SetActive(ctx, "worker-acc-1")

	var wg sync.WaitGroup
	concurrency := 30

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			accID := fmt.Sprintf("worker-acc-%d", (workerID%numAccounts)+1)

			// Record metric
			err := metricsRepo.Record(ctx, &domain.TokenMetric{
				AccountID:        accID,
				RequestPath:      "/v1internal:streamGenerateContent",
				PromptTokens:     int64(10 + workerID),
				CandidatesTokens: int64(5 + workerID),
			})
			if err != nil {
				t.Errorf("worker %d record metric failed: %v", workerID, err)
			}

			// Record event
			err = eventRepo.Record(ctx, &domain.ProxyEvent{
				Type:      domain.EventTypeRequestSuccess,
				AccountID: accID,
				Message:   fmt.Sprintf("request handled by worker %d", workerID),
			})
			if err != nil {
				t.Errorf("worker %d record event failed: %v", workerID, err)
			}

			// Upsert quota bucket
			err = quotaRepo.UpsertBuckets(ctx, []*domain.QuotaBucket{
				{
					AccountID:         accID,
					BucketID:          "daily-chat",
					Window:            domain.QuotaWindowDaily,
					RemainingFraction: 0.95,
					RemainingAmount:   950,
					ResetTime:         time.Now().Add(24 * time.Hour),
				},
			})
			if err != nil {
				t.Errorf("worker %d upsert bucket failed: %v", workerID, err)
			}

			// Read active account
			active, err := accRepo.GetActive(ctx)
			if err != nil && !errors.Is(err, domain.ErrNoActiveAccount) {
				t.Errorf("worker %d get active failed: %v", workerID, err)
			}
			_ = active

			// Every 5th worker rotates the active account
			if workerID%5 == 0 {
				if err := accRepo.SetActive(ctx, accID); err != nil {
					t.Errorf("worker %d set active failed: %v", workerID, err)
				}
			}
		}(i)
	}

	wg.Wait()

	// Verify all metrics and events were persisted without locks or data loss
	summary, err := metricsRepo.GetSummary(ctx, "", "lifetime")
	if err != nil {
		t.Fatalf("GetSummary failed: %v", err)
	}
	if summary.TotalRequests != int64(concurrency) {
		t.Errorf("expected %d recorded requests, got %d", concurrency, summary.TotalRequests)
	}

	events, err := eventRepo.ListRecent(ctx, concurrency*2)
	if err != nil {
		t.Fatalf("ListRecent failed: %v", err)
	}
	if len(events) != concurrency {
		t.Errorf("expected %d events, got %d", concurrency, len(events))
	}
}

func TestGetNextAvailableForModel_IgnoresPrunedUndiscoveredModel(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	accRepo := sqlite.NewAccountRepository(db)
	ctx := context.Background()

	acc := &domain.Account{ID: "acc-model-1", Email: "m1@example.com", RefreshToken: "rt1", Status: domain.AccountStatusActive}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// First discover two models so discovered=1 exists, then prune model-a (leaving discovered=0, enabled=1).
	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "claude-sonnet-4-6", DisplayName: "Sonnet", Category: "claude_gpt"},
		{ID: "claude-opus-4-6", DisplayName: "Opus", Category: "claude_gpt"},
	}); err != nil {
		t.Fatalf("UpsertAccountModels(initial): %v", err)
	}
	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "claude-opus-4-6", DisplayName: "Opus", Category: "claude_gpt"},
	}); err != nil {
		t.Fatalf("UpsertAccountModels(prune): %v", err)
	}

	if _, err := accRepo.GetNextAvailableForModel(ctx, domain.CategoryClaudeGPT, "claude-sonnet-4-6", ""); err == nil {
		t.Error("expected error for pruned undiscovered model, got nil")
	}
	got, err := accRepo.GetNextAvailableForModel(ctx, domain.CategoryClaudeGPT, "claude-opus-4-6", "")
	if err != nil || got.ID != acc.ID {
		t.Errorf("expected %s for discovered model, got %+v, err=%v", acc.ID, got, err)
	}
}

func TestIsAccountAvailableForCategory_ExhaustedWithElapsedReset(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	accRepo := sqlite.NewAccountRepository(db)
	quotaRepo := sqlite.NewQuotaRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	accElapsed := &domain.Account{ID: "acc-el", Email: "el@example.com", RefreshToken: "rt1", Status: domain.AccountStatusExhausted}
	accZero := &domain.Account{ID: "acc-zr", Email: "zr@example.com", RefreshToken: "rt2", Status: domain.AccountStatusExhausted}
	_ = accRepo.Create(ctx, accElapsed)
	_ = accRepo.Create(ctx, accZero)

	_ = quotaRepo.UpsertBuckets(ctx, []*domain.QuotaBucket{
		{AccountID: "acc-el", BucketID: "claude-5h", Window: "5h", RemainingFraction: 0.0, ResetTime: now.Add(-1 * time.Minute)},
		{AccountID: "acc-zr", BucketID: "claude-5h", Window: "5h", RemainingFraction: 0.0, ResetTime: time.Time{}},
	})

	okElapsed, err := accRepo.IsAccountAvailableForCategory(ctx, "acc-el", domain.CategoryClaudeGPT)
	if err != nil || !okElapsed {
		t.Errorf("expected elapsed reset account to be available, got ok=%v, err=%v", okElapsed, err)
	}
	okZero, err := accRepo.IsAccountAvailableForCategory(ctx, "acc-zr", domain.CategoryClaudeGPT)
	if err != nil || okZero {
		t.Errorf("expected zero reset account NOT to be available, got ok=%v, err=%v", okZero, err)
	}
}

func TestGetActiveForCategory_SkipsDisabledOrErroredPinAndFallback(t *testing.T) {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer db.Close()

	accRepo := sqlite.NewAccountRepository(db)
	ctx := context.Background()

	accDisabled := &domain.Account{ID: "acc-dis", Email: "dis@example.com", RefreshToken: "rt1", Status: domain.AccountStatusDisabled, IsActive: true}
	accActive := &domain.Account{ID: "acc-act", Email: "act@example.com", RefreshToken: "rt2", Status: domain.AccountStatusActive}
	_ = accRepo.Create(ctx, accDisabled)
	_ = accRepo.Create(ctx, accActive)

	// Pool mode: pinned disabled account must rotate to accActive.
	_ = accRepo.SetActiveForCategory(ctx, domain.CategoryClaudeGPT, accDisabled.ID)
	got, err := accRepo.GetActiveForCategory(ctx, domain.CategoryClaudeGPT)
	if err != nil || got.ID != accActive.ID {
		t.Fatalf("pool mode: expected rotation to %s, got %+v, err=%v", accActive.ID, got, err)
	}

	// Solo mode: pinned error account must return ErrNoActiveAccount.
	_ = accRepo.UpdateStatus(ctx, accActive.ID, domain.AccountStatusError)
	_ = accRepo.SetCategoryRoutingMode(ctx, domain.CategoryClaudeGPT, domain.RoutingModeSolo)
	if _, err := accRepo.GetActiveForCategory(ctx, domain.CategoryClaudeGPT); err != domain.ErrNoActiveAccount {
		t.Errorf("solo mode: expected ErrNoActiveAccount, got %v", err)
	}
}

func TestAccountRepository_ModelPriorityPins(t *testing.T) {
	_, accRepo, quotaRepo, _, _ := setupTestStore(t)
	ctx := context.Background()

	accA := &domain.Account{ID: "acc-a", Email: "a@example.com", RefreshToken: "rt-a", Status: domain.AccountStatusActive}
	accB := &domain.Account{ID: "acc-b", Email: "b@example.com", RefreshToken: "rt-b", Status: domain.AccountStatusActive}
	if err := accRepo.Create(ctx, accA); err != nil {
		t.Fatalf("create accA: %v", err)
	}
	if err := accRepo.Create(ctx, accB); err != nil {
		t.Fatalf("create accB: %v", err)
	}

	// Unpinned model returns ErrNoActiveAccount
	if _, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != domain.ErrNoActiveAccount {
		t.Fatalf("expected ErrNoActiveAccount for unpinned model, got %v", err)
	}

	// Pin models to accB with mixed case and models/ prefix
	if err := accRepo.SetActiveForModels(ctx, accB.ID, []string{"models/Gemini-3.8-Flash", "gemini-3.8-flash-high"}); err != nil {
		t.Fatalf("SetActiveForModels: %v", err)
	}

	got, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash")
	if err != nil || got.ID != accB.ID {
		t.Fatalf("expected accB for pinned model, got %+v, err=%v", got, err)
	}

	byAcc, err := accRepo.GetActiveModelsByAccount(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelsByAccount: %v", err)
	}
	if len(byAcc[accB.ID]) != 2 || byAcc[accB.ID][0] != "gemini-3.8-flash" || byAcc[accB.ID][1] != "gemini-3.8-flash-high" {
		t.Fatalf("unexpected GetActiveModelsByAccount result: %+v", byAcc)
	}

	// Exhaust accB's gemini bucket -> GetActiveForModel returns ErrNoActiveAccount, but pin remains saved
	future := time.Now().UTC().Add(1 * time.Hour)
	if err := quotaRepo.UpsertBuckets(ctx, []*domain.QuotaBucket{{
		AccountID:         accB.ID,
		BucketID:          "gemini-5h",
		Window:            "5h",
		RemainingFraction: 0.0,
		ResetTime:         future,
	}}); err != nil {
		t.Fatalf("upsert quota: %v", err)
	}
	if _, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != domain.ErrNoActiveAccount {
		t.Fatalf("expected ErrNoActiveAccount when pinned account exhausted, got %v", err)
	}
	byAccAfterExhaust, _ := accRepo.GetActiveModelsByAccount(ctx)
	if len(byAccAfterExhaust[accB.ID]) != 2 {
		t.Fatalf("expected pin to remain saved during exhaustion, got %+v", byAccAfterExhaust)
	}

	// Restore quota -> GetActiveForModel automatically snaps back to accB
	if err := quotaRepo.UpsertBuckets(ctx, []*domain.QuotaBucket{{
		AccountID:         accB.ID,
		BucketID:          "gemini-5h",
		Window:            "5h",
		RemainingFraction: 0.8,
		ResetTime:         future,
	}}); err != nil {
		t.Fatalf("restore quota: %v", err)
	}
	got, err = accRepo.GetActiveForModel(ctx, "gemini-3.8-flash")
	if err != nil || got.ID != accB.ID {
		t.Fatalf("expected accB after quota recovery, got %+v, err=%v", got, err)
	}

	// Disabled model rule on accB -> GetActiveForModel returns ErrNoActiveAccount
	if err := accRepo.UpdateAccountModelRule(ctx, &domain.AccountModelRule{
		AccountID: accB.ID,
		ModelID:   "gemini-3.8-flash",
		Enabled:   false,
	}); err != nil {
		t.Fatalf("UpdateAccountModelRule: %v", err)
	}
	if _, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != domain.ErrNoActiveAccount {
		t.Fatalf("expected ErrNoActiveAccount when model rule disabled, got %v", err)
	}

	// Re-pinning re-enables the disabled rule
	if err := accRepo.SetActiveForModels(ctx, accB.ID, []string{"gemini-3.8-flash"}); err != nil {
		t.Fatalf("re-pin SetActiveForModels: %v", err)
	}
	if got, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != nil || got.ID != accB.ID {
		t.Fatalf("expected accB after re-pinning, got %+v, err=%v", got, err)
	}

	// ClearActiveForModels scoped to accA should not remove accB's pin
	if err := accRepo.ClearActiveForModels(ctx, accA.ID, []string{"gemini-3.8-flash"}); err != nil {
		t.Fatalf("ClearActiveForModels(accA): %v", err)
	}
	if got, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != nil || got.ID != accB.ID {
		t.Fatalf("expected accB pin preserved when clearing with accA, got %+v, err=%v", got, err)
	}

	// ClearActiveForModels scoped to accB removes the pin
	if err := accRepo.ClearActiveForModels(ctx, accB.ID, []string{"gemini-3.8-flash"}); err != nil {
		t.Fatalf("ClearActiveForModels(accB): %v", err)
	}
	if _, err := accRepo.GetActiveForModel(ctx, "gemini-3.8-flash"); err != domain.ErrNoActiveAccount {
		t.Fatalf("expected ErrNoActiveAccount after clear, got %v", err)
	}

	// Cascade delete on account deletion removes remaining pins
	if err := accRepo.Delete(ctx, accB.ID); err != nil {
		t.Fatalf("Delete(accB): %v", err)
	}
	byAccFinal, _ := accRepo.GetActiveModelsByAccount(ctx)
	if len(byAccFinal[accB.ID]) != 0 {
		t.Fatalf("expected cascade delete of pins, got %+v", byAccFinal)
	}
}

func TestUpsertAccountModels_PrunesStaleModelPriorityPins(t *testing.T) {
	_, accRepo, _, _, _ := setupTestStore(t)
	ctx := context.Background()

	acc := &domain.Account{ID: "acc-prune-pins", Email: "prune@example.com", RefreshToken: "rt-p", Status: domain.AccountStatusActive}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "gemini-2.5-flash", DisplayName: "Gemini 2.5 Flash", Category: "gemini"},
		{ID: "gemini-4-hydrogen-high", DisplayName: "Gemini 4 Hydrogen (High)", Category: "gemini"},
	}); err != nil {
		t.Fatalf("UpsertAccountModels(initial): %v", err)
	}

	if err := accRepo.SetActiveForModels(ctx, acc.ID, []string{"gemini-2.5-flash", "gemini-4-hydrogen-high"}); err != nil {
		t.Fatalf("SetActiveForModels: %v", err)
	}

	// Re-discover only gemini-4-hydrogen-high: stale pins must be deleted from active_model_accounts.
	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "gemini-4-hydrogen-high", DisplayName: "Gemini 4 Hydrogen (High)", Category: "gemini"},
	}); err != nil {
		t.Fatalf("UpsertAccountModels(prune): %v", err)
	}

	afterPrune, err := accRepo.GetActiveModelsByAccount(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelsByAccount(after): %v", err)
	}
	if len(afterPrune[acc.ID]) != 1 || afterPrune[acc.ID][0] != "gemini-4-hydrogen-high" {
		t.Fatalf("expected only surviving pin after prune, got %+v", afterPrune[acc.ID])
	}
	if _, err := accRepo.GetActiveForModel(ctx, "gemini-2.5-flash"); err != domain.ErrNoActiveAccount {
		t.Fatalf("expected ErrNoActiveAccount for pruned pin, got %v", err)
	}

	// Even if a pin row exists for a stale (discovered=0) model on an account with discovered rules,
	// GetActiveModelsByAccount must omit it.
	if err := accRepo.SetActiveForModels(ctx, acc.ID, []string{"gemini-2.5-flash"}); err != nil {
		t.Fatalf("SetActiveForModels(stale): %v", err)
	}
	afterStalePin, err := accRepo.GetActiveModelsByAccount(ctx)
	if err != nil {
		t.Fatalf("GetActiveModelsByAccount(stale): %v", err)
	}
	if len(afterStalePin[acc.ID]) != 1 || afterStalePin[acc.ID][0] != "gemini-4-hydrogen-high" {
		t.Fatalf("expected stale discovered=0 pin to be omitted, got %+v", afterStalePin[acc.ID])
	}
}

func TestUpsertAccountModels_PersistsAndUpdatesInPicker(t *testing.T) {
	_, accRepo, _, _, _ := setupTestStore(t)
	ctx := context.Background()

	acc := &domain.Account{ID: "acc-picker", Email: "picker@example.com", RefreshToken: "rt-pk", Status: domain.AccountStatusActive}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "gemini-4-hydrogen-high", DisplayName: "Gemini 4 Hydrogen (High)", Category: "gemini", InPicker: true},
		{ID: "gemini-2.5-flash", DisplayName: "Gemini 3.5 Flash Lite (gemini-2.5-flash)", Category: "gemini", InPicker: false},
	}); err != nil {
		t.Fatalf("UpsertAccountModels: %v", err)
	}

	rules, err := accRepo.ListAccountModelRules(ctx, acc.ID)
	if err != nil {
		t.Fatalf("ListAccountModelRules: %v", err)
	}
	byID := make(map[string]*domain.AccountModelRule, len(rules))
	for _, r := range rules {
		byID[r.ModelID] = r
	}
	if !byID["gemini-4-hydrogen-high"].InPicker {
		t.Errorf("expected gemini-4-hydrogen-high InPicker=true")
	}
	if byID["gemini-2.5-flash"].InPicker {
		t.Errorf("expected gemini-2.5-flash InPicker=false")
	}

	// Verify ON CONFLICT updates in_picker.
	if err := accRepo.UpsertAccountModels(ctx, acc.ID, []*domain.ModelInfo{
		{ID: "gemini-4-hydrogen-high", DisplayName: "Gemini 4 Hydrogen (High)", Category: "gemini", InPicker: false},
		{ID: "gemini-2.5-flash", DisplayName: "Gemini 3.5 Flash Lite (gemini-2.5-flash)", Category: "gemini", InPicker: true},
	}); err != nil {
		t.Fatalf("UpsertAccountModels(update): %v", err)
	}
	rules2, _ := accRepo.ListAccountModelRules(ctx, acc.ID)
	for _, r := range rules2 {
		byID[r.ModelID] = r
	}
	if byID["gemini-4-hydrogen-high"].InPicker {
		t.Errorf("expected gemini-4-hydrogen-high InPicker updated to false")
	}
	if !byID["gemini-2.5-flash"].InPicker {
		t.Errorf("expected gemini-2.5-flash InPicker updated to true")
	}
}
