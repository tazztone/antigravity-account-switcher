package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/store/sqlite"
)

func TestParseUpstreamError_ValidationRequired_ErrorInfo(t *testing.T) {
	payload := `{
		"error": {
			"code": 403,
			"message": "Verify your account to continue.",
			"status": "PERMISSION_DENIED",
			"details": [
				{
					"@type": "type.googleapis.com/google.rpc.ErrorInfo",
					"reason": "VALIDATION_REQUIRED",
					"domain": "cloudcode-pa.googleapis.com",
					"metadata": {
						"validation_url": "https://accounts.google.com/signin/continue?sarp=1&scc=1",
						"validation_url_link_text": "Verify your account",
						"appeal_url": "https://support.google.com/accounts/contact/disabled2",
						"error_id": "c0a71e7d-a31e-4af7-8239-e6aec09c3d25-4"
					}
				}
			]
		}
	}`

	info := ParseUpstreamError(http.StatusForbidden, "", []byte(payload))
	if info == nil {
		t.Fatal("expected non-nil UpstreamErrorInfo")
	}
	if !info.ValidationRequired {
		t.Fatalf("expected ValidationRequired=true")
	}
	if info.StatusCode != 403 {
		t.Errorf("StatusCode = %d, want 403", info.StatusCode)
	}
	if info.Reason != "VALIDATION_REQUIRED" {
		t.Errorf("Reason = %q, want VALIDATION_REQUIRED", info.Reason)
	}
	if info.Status != "PERMISSION_DENIED" {
		t.Errorf("Status = %q, want PERMISSION_DENIED", info.Status)
	}
	if info.ValidationURL != "https://accounts.google.com/signin/continue?sarp=1&scc=1" {
		t.Errorf("ValidationURL = %q", info.ValidationURL)
	}
	if info.ValidationURLText != "Verify your account" {
		t.Errorf("ValidationURLText = %q", info.ValidationURLText)
	}
	if info.AppealURL != "https://support.google.com/accounts/contact/disabled2" {
		t.Errorf("AppealURL = %q", info.AppealURL)
	}
	if info.ErrorID != "c0a71e7d-a31e-4af7-8239-e6aec09c3d25-4" {
		t.Errorf("ErrorID = %q", info.ErrorID)
	}
	if info.RawBodySnippet == "" {
		t.Errorf("expected non-empty RawBodySnippet")
	}
}

func TestParseUpstreamError_ValidationRequired_ArrayFormat(t *testing.T) {
	payload := `[{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"reason":"VALIDATION_REQUIRED","metadata":{"validationUrl":"https://accounts.google.com/verify/123"}}]}}]`
	info := ParseUpstreamError(http.StatusForbidden, "", []byte(payload))
	if info == nil || !info.ValidationRequired {
		t.Fatalf("expected ValidationRequired=true, got %+v", info)
	}
	if info.ValidationURL != "https://accounts.google.com/verify/123" {
		t.Errorf("ValidationURL = %q", info.ValidationURL)
	}
}

func TestParseUpstreamError_ValidationRequired_GzipAndSSE(t *testing.T) {
	rawJSON := `{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"reason":"VALIDATION_REQUIRED","metadata":{"validation_url":"https://accounts.google.com/verify/gzip"}}]}}`
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(rawJSON))
	_ = gzw.Close()

	info := ParseUpstreamError(http.StatusForbidden, "gzip", gzBuf.Bytes())
	if info == nil || !info.ValidationRequired || info.ValidationURL != "https://accounts.google.com/verify/gzip" {
		t.Fatalf("gzip parse failed: %+v", info)
	}

	sseChunk := []byte(`data: {"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"reason":"VALIDATION_REQUIRED","metadata":{"validation_url":"https://accounts.google.com/verify/sse"}}]}}`)
	sseInfo := ParseUpstreamError(0, "", sseChunk)
	if sseInfo == nil || !sseInfo.ValidationRequired || sseInfo.ValidationURL != "https://accounts.google.com/verify/sse" {
		t.Fatalf("SSE parse failed: %+v", sseInfo)
	}

	if nonErr := ParseUpstreamError(0, "", []byte(`data: {"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`)); nonErr != nil {
		t.Fatalf("expected nil for non-error SSE chunk, got %+v", nonErr)
	}
}

func TestParseUpstreamError_ValidationRequired_HelpLinksAndMessageFallback(t *testing.T) {
	helpPayload := `{
		"error": {
			"code": 403,
			"message": "Verification required",
			"status": "PERMISSION_DENIED",
			"details": [
				{
					"@type": "type.googleapis.com/google.rpc.Help",
					"links": [
						{"description": "Verify your account now", "url": "https://myaccount.google.com/age-verification"}
					]
				}
			]
		}
	}`
	info := ParseUpstreamError(http.StatusForbidden, "", []byte(helpPayload))
	if info == nil || !info.ValidationRequired {
		t.Fatalf("expected ValidationRequired=true, got %+v", info)
	}
	if info.ValidationURL != "https://myaccount.google.com/age-verification" {
		t.Errorf("ValidationURL = %q", info.ValidationURL)
	}
	if info.ValidationURLText != "Verify your account now" {
		t.Errorf("ValidationURLText = %q", info.ValidationURLText)
	}

	msgPayload := `{"error":{"code":403,"message":"Please verify your account at https://accounts.google.com/check?id=9.","status":"PERMISSION_DENIED"}}`
	info2 := ParseUpstreamError(http.StatusForbidden, "", []byte(msgPayload))
	if info2 == nil || !info2.ValidationRequired {
		t.Fatalf("expected ValidationRequired=true, got %+v", info2)
	}
	if info2.ValidationURL != "https://accounts.google.com/check?id=9" {
		t.Errorf("ValidationURL = %q", info2.ValidationURL)
	}
}

func TestParseUpstreamError_RejectsUnsafeURLSchemes(t *testing.T) {
	cases := []string{
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"http://accounts.google.com/insecure",
	}
	for _, bad := range cases {
		payload := `{"error":{"code":403,"message":"Verify your account","status":"PERMISSION_DENIED","details":[{"reason":"VALIDATION_REQUIRED","metadata":{"validation_url":"` + bad + `","appeal_url":"` + bad + `"}}]}}`
		info := ParseUpstreamError(http.StatusForbidden, "", []byte(payload))
		if info == nil {
			t.Fatalf("expected info for %q", bad)
		}
		if info.ValidationURL != "" {
			t.Errorf("expected unsafe ValidationURL %q to be rejected, got %q", bad, info.ValidationURL)
		}
		if info.AppealURL != "" {
			t.Errorf("expected unsafe AppealURL %q to be rejected, got %q", bad, info.AppealURL)
		}
	}
}

func TestParseUpstreamError_NonValidationErrors(t *testing.T) {
	perm := ParseUpstreamError(http.StatusForbidden, "", []byte(`{"error":{"code":403,"message":"Caller does not have permission","status":"PERMISSION_DENIED"}}`))
	if perm == nil || perm.ValidationRequired || perm.Status != "PERMISSION_DENIED" {
		t.Fatalf("unexpected perm parse: %+v", perm)
	}

	srv := ParseUpstreamError(http.StatusInternalServerError, "", []byte(`{"error":{"code":500,"message":"Internal backend error","status":"INTERNAL"}}`))
	if srv == nil || srv.ValidationRequired || srv.StatusCode != 500 || srv.Message != "Internal backend error" {
		t.Fatalf("unexpected 500 parse: %+v", srv)
	}

	plain := ParseUpstreamError(http.StatusBadGateway, "", []byte("  Bad   Gateway\nupstream reset  "))
	if plain == nil || plain.ValidationRequired || plain.StatusCode != 502 || plain.Message != "Bad Gateway upstream reset" {
		t.Fatalf("unexpected 502 plain parse: %+v", plain)
	}
}

func newUpstreamErrorTestDB(t *testing.T) (*sqlite.AccountRepository, *sqlite.EventRepository) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.NewAccountRepository(db), sqlite.NewEventRepository(db)
}

func TestProxyHandler_ValidationRequired403_EmitsEventAndPreservesBody(t *testing.T) {
	ctx := context.Background()
	accRepo, eventRepo := newUpstreamErrorTestDB(t)
	now := time.Now().UTC()

	acc := &domain.Account{
		ID:          "acc-verify-1",
		Email:       "verifyme@gmail.com",
		AccessToken: "tok-verify-1",
		IsActive:    true,
		Status:      domain.AccountStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	upstreamBody := `{"error":{"code":403,"message":"Verify your account to continue.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"VALIDATION_REQUIRED","metadata":{"validation_url":"https://accounts.google.com/signin/continue?test=1","validation_url_link_text":"Verify Account"}}]}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(upstreamBody))
	}))
	defer upstream.Close()

	broadcaster := NewBroadcaster(16)
	eventsCh, unsub := broadcaster.Subscribe()
	defer unsub()

	handler, err := NewProxyHandler(
		accRepo,
		WithTargetURL(upstream.URL),
		WithEventBroadcaster(broadcaster),
		WithEventRepository(eventRepo),
	)
	if err != nil {
		t.Fatalf("NewProxyHandler: %v", err)
	}
	proxySrv := httptest.NewServer(handler)
	defer proxySrv.Close()

	resp, err := http.Post(proxySrv.URL+"/v1internal/models/gemini-4-hydrogen:generateContent", "application/json", strings.NewReader(`{"model":"gemini-4-hydrogen","contents":[]}`))
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer resp.Body.Close()

	gotBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if string(gotBody) != upstreamBody {
		t.Fatalf("body mismatch: got %q, want %q", string(gotBody), upstreamBody)
	}

	select {
	case evt := <-eventsCh:
		if evt.Type != domain.EventTypeError {
			t.Fatalf("event type = %q, want error", evt.Type)
		}
		if evt.ID == 0 {
			t.Errorf("expected persisted event ID > 0 before broadcast")
		}
		if evt.Details["validation_required"] != true {
			t.Errorf("expected validation_required=true, got %v", evt.Details["validation_required"])
		}
		if evt.Details["validation_url"] != "https://accounts.google.com/signin/continue?test=1" {
			t.Errorf("unexpected validation_url: %v", evt.Details["validation_url"])
		}
		if evt.Details["account_email"] != "verifyme@gmail.com" {
			t.Errorf("unexpected account_email: %v", evt.Details["account_email"])
		}
		if evt.Details["requested_model"] != "gemini-4-hydrogen" {
			t.Errorf("unexpected requested_model: %v", evt.Details["requested_model"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for broadcast error event")
	}

	recent, err := eventRepo.ListRecent(ctx, 5)
	if err != nil || len(recent) == 0 {
		t.Fatalf("expected persisted event in SQLite, err=%v len=%d", err, len(recent))
	}
	if recent[0].Type != domain.EventTypeError {
		t.Errorf("persisted event type = %q, want error", recent[0].Type)
	}

	dbAcc, err := accRepo.GetByID(ctx, acc.ID)
	if err != nil || dbAcc.Status != domain.AccountStatusActive || !dbAcc.IsActive {
		t.Fatalf("account should remain active after 403 validation required: %+v err=%v", dbAcc, err)
	}
}

func TestProxyHandler_SSEErrorChunk_ValidationRequired_EmitsEvent(t *testing.T) {
	ctx := context.Background()
	accRepo, eventRepo := newUpstreamErrorTestDB(t)
	now := time.Now().UTC()

	acc := &domain.Account{
		ID:          "acc-sse-verify",
		Email:       "sseverify@gmail.com",
		AccessToken: "tok-sse-verify",
		IsActive:    true,
		Status:      domain.AccountStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	ssePayload := "data: {\"error\":{\"code\":403,\"message\":\"Verify your account to continue.\",\"status\":\"PERMISSION_DENIED\",\"details\":[{\"reason\":\"VALIDATION_REQUIRED\",\"metadata\":{\"validation_url\":\"https://accounts.google.com/verify/stream\"}}]}}\n\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(ssePayload))
	}))
	defer upstream.Close()

	broadcaster := NewBroadcaster(16)
	eventsCh, unsub := broadcaster.Subscribe()
	defer unsub()

	handler, err := NewProxyHandler(
		accRepo,
		WithTargetURL(upstream.URL),
		WithEventBroadcaster(broadcaster),
		WithEventRepository(eventRepo),
	)
	if err != nil {
		t.Fatalf("NewProxyHandler: %v", err)
	}
	proxySrv := httptest.NewServer(handler)
	defer proxySrv.Close()

	req, _ := http.NewRequest(http.MethodPost, proxySrv.URL+"/v1internal:streamGenerateContent?alt=sse", strings.NewReader(`{"model":"gemini-4-hydrogen"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy SSE request failed: %v", err)
	}
	defer resp.Body.Close()

	gotBody, _ := io.ReadAll(resp.Body)
	if string(gotBody) != ssePayload {
		t.Fatalf("SSE stream mismatch: got %q, want %q", string(gotBody), ssePayload)
	}

	select {
	case evt := <-eventsCh:
		if evt.Type != domain.EventTypeError {
			t.Fatalf("event type = %q, want error", evt.Type)
		}
		if evt.Details["validation_required"] != true {
			t.Errorf("expected validation_required=true, got %v", evt.Details["validation_required"])
		}
		if evt.Details["validation_url"] != "https://accounts.google.com/verify/stream" {
			t.Errorf("unexpected validation_url: %v", evt.Details["validation_url"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE error event")
	}
}

func TestProxyHandler_Non2xxUpstreamError_EmitsErrorEvent(t *testing.T) {
	ctx := context.Background()
	accRepo, eventRepo := newUpstreamErrorTestDB(t)
	now := time.Now().UTC()

	acc := &domain.Account{
		ID:          "acc-500",
		Email:       "err500@gmail.com",
		AccessToken: "tok-500",
		IsActive:    true,
		Status:      domain.AccountStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := accRepo.Create(ctx, acc); err != nil {
		t.Fatalf("create account: %v", err)
	}

	upstreamBody := `{"error":{"code":500,"message":"Internal backend error","status":"INTERNAL"}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(upstreamBody))
	}))
	defer upstream.Close()

	broadcaster := NewBroadcaster(16)
	eventsCh, unsub := broadcaster.Subscribe()
	defer unsub()

	handler, err := NewProxyHandler(
		accRepo,
		WithTargetURL(upstream.URL),
		WithEventBroadcaster(broadcaster),
		WithEventRepository(eventRepo),
	)
	if err != nil {
		t.Fatalf("NewProxyHandler: %v", err)
	}
	proxySrv := httptest.NewServer(handler)
	defer proxySrv.Close()

	resp, err := http.Post(proxySrv.URL+"/v1internal/models/gemini-4-hydrogen:generateContent", "application/json", strings.NewReader(`{"model":"gemini-4-hydrogen"}`))
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer resp.Body.Close()

	gotBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", resp.StatusCode)
	}
	if string(gotBody) != upstreamBody {
		t.Fatalf("body mismatch: got %q, want %q", string(gotBody), upstreamBody)
	}

	select {
	case evt := <-eventsCh:
		if evt.Type != domain.EventTypeError {
			t.Fatalf("event type = %q, want error", evt.Type)
		}
		if evt.Details["status_code"] != 500 {
			t.Errorf("status_code = %v, want 500", evt.Details["status_code"])
		}
		if evt.Details["account_email"] != "err500@gmail.com" {
			t.Errorf("account_email = %v", evt.Details["account_email"])
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for 500 error event")
	}
}
