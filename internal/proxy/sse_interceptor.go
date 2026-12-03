package proxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
)

// RawUsageMetadata represents the JSON structure of usageMetadata in Cloud Code PA and Gemini SSE chunks.
type RawUsageMetadata struct {
	PromptTokenCount             int64 `json:"promptTokenCount"`
	CandidatesTokenCount         int64 `json:"candidatesTokenCount"`
	TotalTokenCount              int64 `json:"totalTokenCount"`
	CachedContentTokenCount      int64 `json:"cachedContentTokenCount,omitempty"`
	ThoughtsTokenCount           int64 `json:"thoughtsTokenCount,omitempty"`
	ToolUsePromptTokenCount      int64 `json:"toolUsePromptTokenCount,omitempty"`
	CacheCreationInputTokenCount int64 `json:"cacheCreationInputTokenCount,omitempty"`
	CacheCreationInputTokens     int64 `json:"cache_creation_input_tokens,omitempty"`
}

func (u *RawUsageMetadata) cacheCreationTokens() int64 {
	if u == nil {
		return 0
	}
	if u.CacheCreationInputTokenCount > 0 {
		return u.CacheCreationInputTokenCount
	}
	return u.CacheCreationInputTokens
}

// SSEChunk represents an event chunk supporting both nested (Google Cloud Code PA)
// and direct root (Gemini API) usageMetadata schemas, plus modelVersion.
type SSEChunk struct {
	Response *struct {
		UsageMetadata *RawUsageMetadata `json:"usageMetadata,omitempty"`
		ModelVersion  string            `json:"modelVersion,omitempty"`
	} `json:"response,omitempty"`
	UsageMetadata *RawUsageMetadata `json:"usageMetadata,omitempty"`
	ModelVersion  string            `json:"modelVersion,omitempty"`
}

// StreamAndInterceptSSE streams bytes from upstream to downstream line-by-line
// using http.Flusher in real-time for zero streaming latency, and inspects SSE data lines
// to extract usageMetadata. Asynchronously records metrics in a defer block using
// a detached context to ensure tokens are recorded even if the client disconnects.
func StreamAndInterceptSSE(
	ctx context.Context,
	w http.ResponseWriter,
	upstreamBody io.Reader,
	accountID string,
	requestPath string,
	metricsRepo domain.MetricsRepository,
	eventBroadcaster domain.EventBroadcaster,
) error {
	return StreamAndInterceptSSEWithMeta(ctx, w, upstreamBody, accountID, requestPath, nil, metricsRepo, eventBroadcaster)
}

// StreamAndInterceptSSEWithMeta streams SSE bytes like StreamAndInterceptSSE and enriches
// emitted token events with extracted request telemetry when meta is non-nil.
func StreamAndInterceptSSEWithMeta(
	ctx context.Context,
	w http.ResponseWriter,
	upstreamBody io.Reader,
	accountID string,
	requestPath string,
	meta *RequestTelemetry,
	metricsRepo domain.MetricsRepository,
	eventBroadcaster domain.EventBroadcaster,
) error {
	return streamAndInterceptSSE(ctx, w, upstreamBody, accountID, requestPath, meta, metricsRepo, eventBroadcaster, nil, nil)
}

func streamAndInterceptSSE(
	ctx context.Context,
	w http.ResponseWriter,
	upstreamBody io.Reader,
	accountID string,
	requestPath string,
	meta *RequestTelemetry,
	metricsRepo domain.MetricsRepository,
	eventBroadcaster domain.EventBroadcaster,
	eventRepo domain.EventRepository,
	acc *domain.Account,
) error {
	flusher, isFlusher := w.(http.Flusher)
	bufR := bufio.NewReader(upstreamBody)
	var bodyReader io.Reader = bufR

	// Detect and decompress gzip payload if upstream returned compressed stream
	if magic, err := bufR.Peek(2); err == nil && len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		if gzReader, err := gzip.NewReader(bufR); err == nil {
			defer gzReader.Close()
			bodyReader = gzReader
		}
	}
	reader := bufio.NewReader(bodyReader)
	var capturedUsage *RawUsageMetadata
	var capturedModelVersion string
	var emittedStreamErr bool

	// Resilience: In defer, if capturedUsage != nil, persist asynchronously
	// with a detached context so mid-stream disconnects never drop token metrics.
	defer func() {
		recordUsageMetricAsync(capturedUsage, capturedModelVersion, accountID, requestPath, meta, metricsRepo, eventBroadcaster)
	}()

	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			// Check for SSE data line containing usageMetadata, modelVersion, or error before writing,
			// ensuring that if the downstream write fails due to client abort,
			// we have already parsed the metadata for persistence.
			trimmed := bytes.TrimSpace(line)
			if bytes.HasPrefix(trimmed, []byte("data:")) {
				dataContent := bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
				// Fast path: substring search before JSON unmarshaling
				if bytes.Contains(dataContent, []byte("usageMetadata")) || bytes.Contains(dataContent, []byte("modelVersion")) {
					usage, mVer := parseSSEData(dataContent)
					if usage != nil {
						capturedUsage = usage
					}
					if mVer != "" {
						capturedModelVersion = mVer
					}
				}
				if !emittedStreamErr && bytes.Contains(dataContent, []byte(`"error"`)) {
					if info := ParseUpstreamError(0, "", dataContent); info != nil && (info.ValidationRequired || info.Message != "" || info.Reason != "") {
						emittedStreamErr = true
						accForErr := acc
						if accForErr == nil && accountID != "" {
							accForErr = &domain.Account{ID: accountID}
						}
						reqModel := ""
						if meta != nil {
							reqModel = meta.RequestedModel
						}
						ev := BuildUpstreamErrorEvent(accForErr, reqModel, requestPath, info)
						if ev != nil {
							if eventRepo != nil {
								recCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
								_ = eventRepo.Record(recCtx, ev)
								cancel()
							}
							if eventBroadcaster != nil {
								eventBroadcaster.Broadcast(ev)
							}
						}
					}
				}
			}

			// Write immediately to downstream client
			if _, wErr := w.Write(line); wErr != nil {
				return wErr
			}
			if isFlusher {
				flusher.Flush()
			}
		}

		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
	}

	return nil
}

func parseSSEData(data []byte) (*RawUsageMetadata, string) {
	var chunk SSEChunk
	if err := json.Unmarshal(data, &chunk); err != nil {
		return nil, ""
	}
	var usage *RawUsageMetadata
	var modelVersion string
	if chunk.Response != nil {
		usage = chunk.Response.UsageMetadata
		modelVersion = chunk.Response.ModelVersion
	}
	if usage == nil {
		usage = chunk.UsageMetadata
	}
	if modelVersion == "" {
		modelVersion = chunk.ModelVersion
	}
	return usage, modelVersion
}

// RecordUnaryResponseUsage inspects a non-streaming Cloud Code / Gemini JSON response
// (optionally gzip-encoded) and asynchronously records usageMetadata if present.
func RecordUnaryResponseUsage(
	body []byte,
	isGzip bool,
	accountID string,
	requestPath string,
	meta *RequestTelemetry,
	metricsRepo domain.MetricsRepository,
	eventBroadcaster domain.EventBroadcaster,
) {
	if len(body) == 0 || (metricsRepo == nil && eventBroadcaster == nil) {
		return
	}
	raw := body
	if isGzip || (len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b) {
		gz, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return
		}
		decompressed, err := io.ReadAll(io.LimitReader(gz, 8*1024*1024))
		_ = gz.Close()
		if err != nil {
			return
		}
		raw = decompressed
	}
	if !bytes.Contains(raw, []byte("usageMetadata")) {
		return
	}
	usage, mVer := parseSSEData(raw)
	if usage == nil {
		return
	}
	recordUsageMetricAsync(usage, mVer, accountID, requestPath, meta, metricsRepo, eventBroadcaster)
}

func recordUsageMetricAsync(
	capturedUsage *RawUsageMetadata,
	capturedModelVersion string,
	accountID string,
	requestPath string,
	meta *RequestTelemetry,
	metricsRepo domain.MetricsRepository,
	eventBroadcaster domain.EventBroadcaster,
) {
	if capturedUsage == nil || (metricsRepo == nil && eventBroadcaster == nil) {
		return
	}
	totTokens := capturedUsage.TotalTokenCount
	if totTokens == 0 {
		totTokens = capturedUsage.PromptTokenCount + capturedUsage.CandidatesTokenCount
	}
	model := capturedModelVersion
	var reasoningMode, conversationID string
	if meta != nil {
		if model == "" {
			model = meta.RequestedModel
		}
		reasoningMode = meta.ReasoningMode
		conversationID = meta.ConversationID
	}
	cacheWrite := capturedUsage.cacheCreationTokens()
	metric := &domain.TokenMetric{
		AccountID:           accountID,
		RequestPath:         requestPath,
		Model:               model,
		ReasoningMode:       reasoningMode,
		ConversationID:      conversationID,
		PromptTokens:        capturedUsage.PromptTokenCount,
		CandidatesTokens:    capturedUsage.CandidatesTokenCount,
		TotalTokens:         totTokens,
		CachedContentTokens: capturedUsage.CachedContentTokenCount,
		ThoughtsTokens:      capturedUsage.ThoughtsTokenCount,
		ToolUsePromptTokens: capturedUsage.ToolUsePromptTokenCount,
		CacheCreationTokens: cacheWrite,
		Timestamp:           time.Now().UTC(),
	}

	go func(m *domain.TokenMetric, u *RawUsageMetadata, mVer string) {
		if metricsRepo != nil {
			detachedCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = metricsRepo.Record(detachedCtx, m)
			cancel()
		}

		if eventBroadcaster != nil {
			details := map[string]any{
				"account_id":             accountID,
				"request_path":           requestPath,
				"prompt_tokens":          u.PromptTokenCount,
				"candidates_tokens":      u.CandidatesTokenCount,
				"total_tokens":           m.TotalTokens,
				"cached_content_tokens":  u.CachedContentTokenCount,
				"thoughts_tokens":        u.ThoughtsTokenCount,
				"tool_use_prompt_tokens": u.ToolUsePromptTokenCount,
				"cache_creation_tokens":  m.CacheCreationTokens,
			}
			if mVer != "" {
				details["model_version"] = mVer
			}
			enrichTokenEventDetails(details, meta)
			eventBroadcaster.Broadcast(&domain.ProxyEvent{
				Type:      domain.EventTypeTokensCaptured,
				AccountID: accountID,
				Message:   formatUsageMessageWithMeta(u, mVer, meta),
				Details:   details,
				Timestamp: time.Now().UTC(),
			})
		}
	}(metric, capturedUsage, capturedModelVersion)
}

func formatUsageMessageWithMeta(u *RawUsageMetadata, modelVersion string, meta *RequestTelemetry) string {
	parts := make([]string, 0, 8)
	if modelVersion != "" {
		parts = append(parts, fmt.Sprintf("[%s]", modelVersion))
	}
	if u.PromptTokenCount > 0 {
		parts = append(parts, fmt.Sprintf("prompt: %d", u.PromptTokenCount))
	}
	if u.CandidatesTokenCount > 0 {
		parts = append(parts, fmt.Sprintf("candidates: %d", u.CandidatesTokenCount))
	}
	if u.TotalTokenCount > 0 {
		parts = append(parts, fmt.Sprintf("total: %d", u.TotalTokenCount))
	}
	if u.CachedContentTokenCount > 0 {
		parts = append(parts, fmt.Sprintf("cached: %d", u.CachedContentTokenCount))
	}
	if u.ThoughtsTokenCount > 0 {
		parts = append(parts, fmt.Sprintf("thoughts: %d", u.ThoughtsTokenCount))
	}
	if meta != nil {
		if meta.ReasoningMode != "" {
			parts = append(parts, fmt.Sprintf("mode: %s", meta.ReasoningMode))
		}
		if meta.ConversationID != "" {
			parts = append(parts, fmt.Sprintf("conv: %s", shortConversationID(meta.ConversationID)))
		}
	}
	if len(parts) == 0 {
		return "tokens: 0"
	}
	return strings.Join(parts, ", ")
}

func shortConversationID(id string) string {
	if len(id) > 10 && !strings.HasPrefix(id, "c-") {
		return id[:8]
	}
	return id
}

func enrichTokenEventDetails(details map[string]any, meta *RequestTelemetry) {
	if meta == nil {
		return
	}
	origModel := ""
	if meta.OriginalModel != "" && meta.OriginalModel != meta.RequestedModel {
		origModel = meta.OriginalModel
	}
	strFields := []struct {
		key string
		val string
	}{
		{"requested_model", meta.RequestedModel},
		{"original_model", origModel},
		{"request_type", meta.RequestType},
		{"reasoning_mode", meta.ReasoningMode},
		{"thinking_level", meta.ThinkingLevel},
		{"conversation_id", meta.ConversationID},
		{"conversation_source", meta.ConversationSource},
		{"conversation_snippet", meta.ConversationSnippet},
		{"cascade_id", meta.CascadeID},
		{"root_cascade_id", meta.RootCascadeID},
		{"trajectory_id", meta.TrajectoryID},
		{"user_prompt_id", meta.UserPromptID},
	}
	for _, f := range strFields {
		if f.val != "" {
			details[f.key] = f.val
		}
	}
	if meta.ThinkingBudget != nil {
		details["thinking_budget"] = *meta.ThinkingBudget
	}
	if meta.IncludeThoughts != nil {
		details["include_thoughts"] = *meta.IncludeThoughts
	}
}
