package proxy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Muriel-Gasparini/antigravity-account-switcher/internal/domain"
)

const (
	maxUpstreamErrorDecompressBytes = 512 * 1024
	maxRawBodySnippetBytes          = 1024
	maxPlainMessageRunes            = 300
)

var httpsURLRegex = regexp.MustCompile(`https://[^\s"'<>]+`)

// UpstreamErrorInfo holds structured details extracted from an upstream error payload.
type UpstreamErrorInfo struct {
	StatusCode         int
	Status             string
	Reason             string
	Message            string
	ErrorID            string
	ValidationRequired bool
	ValidationURL      string
	ValidationURLText  string
	AppealURL          string
	RawBodySnippet     string
}

type rawUpstreamErrorEnvelope struct {
	Error *rawUpstreamErrorBody `json:"error"`
}

type rawUpstreamErrorBody struct {
	Code    int                      `json:"code"`
	Message string                   `json:"message"`
	Status  string                   `json:"status"`
	Details []rawUpstreamErrorDetail `json:"details"`
}

type rawUpstreamErrorDetail struct {
	Type     string                  `json:"@type"`
	Reason   string                  `json:"reason"`
	Domain   string                  `json:"domain"`
	Metadata map[string]any          `json:"metadata"`
	Links    []rawUpstreamErrorLinks `json:"links"`
}

type rawUpstreamErrorLinks struct {
	Description string `json:"description"`
	URL         string `json:"url"`
}

// ParseUpstreamError inspects an upstream HTTP error or SSE error payload without mutating body.
// When statusCode == 0 (e.g. SSE data chunk inspection) and no structured "error" object is found,
// it returns nil.
func ParseUpstreamError(statusCode int, contentEncoding string, body []byte) *UpstreamErrorInfo {
	raw := decompressIfGzip(contentEncoding, body)
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("data:")) {
		trimmed = bytes.TrimSpace(bytes.TrimPrefix(trimmed, []byte("data:")))
	}

	errBody := decodeUpstreamErrorBody(trimmed)
	if errBody == nil {
		if statusCode < 400 {
			return nil
		}
		info := &UpstreamErrorInfo{
			StatusCode:     statusCode,
			Message:        collapseAndTruncateRunes(string(trimmed), maxPlainMessageRunes),
			RawBodySnippet: truncateUTF8Bytes(string(trimmed), maxRawBodySnippetBytes),
		}
		lowerMsg := strings.ToLower(info.Message)
		if strings.Contains(lowerMsg, "verify your account") || strings.Contains(lowerMsg, "verification required") {
			info.ValidationRequired = true
			if u := extractFirstHTTPSURL(info.Message); u != "" {
				info.ValidationURL = u
			}
		}
		return info
	}

	effectiveCode := errBody.Code
	if effectiveCode == 0 {
		effectiveCode = statusCode
	}

	info := &UpstreamErrorInfo{
		StatusCode:     effectiveCode,
		Status:         strings.TrimSpace(errBody.Status),
		Message:        strings.TrimSpace(errBody.Message),
		RawBodySnippet: truncateUTF8Bytes(string(trimmed), maxRawBodySnippetBytes),
	}

	var foundMetadataValidationURL bool
	var fallbackHelpURL, fallbackHelpText string

	for _, detail := range errBody.Details {
		if info.Reason == "" && strings.TrimSpace(detail.Reason) != "" {
			info.Reason = strings.TrimSpace(detail.Reason)
		}

		for k, v := range detail.Metadata {
			val := strings.TrimSpace(fmt.Sprint(v))
			if val == "" || val == "<nil>" {
				continue
			}
			switch strings.ToLower(k) {
			case "validation_url", "validationurl", "verification_url", "verificationurl":
				if safe := sanitizeHTTPSURL(val); safe != "" && info.ValidationURL == "" {
					info.ValidationURL = safe
					foundMetadataValidationURL = true
				}
			case "validation_url_link_text", "validationurllinktext":
				if info.ValidationURLText == "" {
					info.ValidationURLText = val
				}
			case "appeal_url", "appealurl":
				if safe := sanitizeHTTPSURL(val); safe != "" && info.AppealURL == "" {
					info.AppealURL = safe
				}
			case "error_id", "errorid":
				if info.ErrorID == "" {
					info.ErrorID = val
				}
			}
		}

		for _, link := range detail.Links {
			safe := sanitizeHTTPSURL(link.URL)
			if safe == "" {
				continue
			}
			descLower := strings.ToLower(link.Description)
			if strings.Contains(descLower, "verify") || strings.Contains(descLower, "validation") {
				if info.ValidationURL == "" {
					info.ValidationURL = safe
					if info.ValidationURLText == "" {
						info.ValidationURLText = strings.TrimSpace(link.Description)
					}
				}
			} else if fallbackHelpURL == "" {
				fallbackHelpURL = safe
				fallbackHelpText = strings.TrimSpace(link.Description)
			}
		}
	}

	reasonUpper := strings.ToUpper(info.Reason)
	msgLower := strings.ToLower(info.Message)
	if foundMetadataValidationURL ||
		strings.Contains(reasonUpper, "VALIDATION_REQUIRED") ||
		strings.Contains(reasonUpper, "VERIFICATION_REQUIRED") ||
		strings.Contains(reasonUpper, "ACCOUNT_VERIFICATION") ||
		strings.Contains(msgLower, "verify your account") ||
		strings.Contains(msgLower, "verification required") {
		info.ValidationRequired = true
	}

	if info.ValidationRequired && info.ValidationURL == "" {
		if fallbackHelpURL != "" {
			info.ValidationURL = fallbackHelpURL
			if info.ValidationURLText == "" {
				info.ValidationURLText = fallbackHelpText
			}
		} else if u := extractFirstHTTPSURL(info.Message); u != "" {
			info.ValidationURL = u
		}
	}

	return info
}

// BuildUpstreamErrorEvent constructs a domain.ProxyEvent from parsed upstream error info.
func BuildUpstreamErrorEvent(acc *domain.Account, model, requestPath string, info *UpstreamErrorInfo) *domain.ProxyEvent {
	if info == nil {
		return nil
	}

	var accID, accEmail string
	if acc != nil {
		accID = acc.ID
		accEmail = acc.Email
	}

	accountLabel := accEmail
	if accountLabel == "" && accID != "" {
		if len(accID) > 8 {
			accountLabel = accID[:8]
		} else {
			accountLabel = accID
		}
	}
	if accountLabel == "" {
		accountLabel = "unknown account"
	}

	modelSuffix := ""
	if model != "" {
		modelSuffix = fmt.Sprintf(" (%s)", model)
	}

	var msg string
	if info.ValidationRequired {
		errMsg := info.Message
		if errMsg == "" {
			errMsg = "account verification required"
		}
		msg = fmt.Sprintf("Verification required for %s%s: %s", accountLabel, modelSuffix, errMsg)
	} else {
		reasonOrStatus := info.Reason
		if reasonOrStatus == "" {
			reasonOrStatus = info.Status
		}
		var header strings.Builder
		if info.StatusCode > 0 {
			fmt.Fprintf(&header, "Upstream HTTP %d", info.StatusCode)
		} else {
			header.WriteString("Upstream error")
		}
		if reasonOrStatus != "" {
			header.WriteString(" ")
			header.WriteString(reasonOrStatus)
		}
		fmt.Fprintf(&header, " on %s%s", accountLabel, modelSuffix)
		if info.Message != "" {
			header.WriteString(": ")
			header.WriteString(info.Message)
		}
		msg = header.String()
	}

	details := make(map[string]any)
	if info.StatusCode > 0 {
		details["status_code"] = info.StatusCode
	}
	if accEmail != "" {
		details["account_email"] = accEmail
	}
	if model != "" {
		details["requested_model"] = model
	}
	if requestPath != "" {
		details["request_path"] = requestPath
	}
	if info.Status != "" {
		details["error_status"] = info.Status
	}
	if info.Reason != "" {
		details["reason"] = info.Reason
	}
	if info.Message != "" {
		details["error_message"] = info.Message
	}
	if info.ErrorID != "" {
		details["error_id"] = info.ErrorID
	}
	if info.ValidationRequired {
		details["validation_required"] = true
	}
	if info.ValidationURL != "" {
		details["validation_url"] = info.ValidationURL
	}
	if info.ValidationURLText != "" {
		details["validation_url_text"] = info.ValidationURLText
	}
	if info.AppealURL != "" {
		details["appeal_url"] = info.AppealURL
	}
	if info.RawBodySnippet != "" {
		details["raw_body_snippet"] = info.RawBodySnippet
	}

	return &domain.ProxyEvent{
		Type:      domain.EventTypeError,
		AccountID: accID,
		Message:   msg,
		Details:   details,
		Timestamp: time.Now().UTC(),
	}
}

func decompressIfGzip(contentEncoding string, body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	isGzip := strings.EqualFold(strings.TrimSpace(contentEncoding), "gzip") ||
		(len(body) >= 2 && body[0] == 0x1f && body[1] == 0x8b)
	if !isGzip {
		return body
	}
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return body
	}
	defer gz.Close()
	decompressed, err := io.ReadAll(io.LimitReader(gz, maxUpstreamErrorDecompressBytes))
	if err != nil || len(decompressed) == 0 {
		return body
	}
	return decompressed
}

func decodeUpstreamErrorBody(trimmed []byte) *rawUpstreamErrorBody {
	if len(trimmed) == 0 {
		return nil
	}
	switch trimmed[0] {
	case '{':
		var env rawUpstreamErrorEnvelope
		if err := json.Unmarshal(trimmed, &env); err == nil && env.Error != nil {
			return env.Error
		}
	case '[':
		var envs []rawUpstreamErrorEnvelope
		if err := json.Unmarshal(trimmed, &envs); err == nil {
			for i := range envs {
				if envs[i].Error != nil {
					return envs[i].Error
				}
			}
		}
	}
	return nil
}

func sanitizeHTTPSURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func extractFirstHTTPSURL(text string) string {
	match := httpsURLRegex.FindString(text)
	if match == "" {
		return ""
	}
	match = strings.TrimRight(match, ".,);]\"'")
	return sanitizeHTTPSURL(match)
}

func collapseAndTruncateRunes(s string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(collapsed) <= maxRunes {
		return collapsed
	}
	runes := []rune(collapsed)
	return string(runes[:maxRunes])
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	trimmed := strings.TrimSpace(s)
	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return trimmed
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(trimmed[cut]) {
		cut--
	}
	return trimmed[:cut]
}
