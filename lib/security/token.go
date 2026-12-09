package security

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
)

type TokenProvider struct {
	tokenHash        [32]byte
	allowQueryToken  bool
	queryWarningOnce *sync.Once
}

// NewTokenProvider creates a token based access check. When allowQueryToken is
// false, only the `Authorization: Bearer <token>` header is accepted; tokens in
// the URL end up in reverse proxy access logs and should be avoided.
func NewTokenProvider(token string, allowQueryToken bool) *TokenProvider {
	return &TokenProvider{
		tokenHash:        sha256.Sum256([]byte(token)),
		allowQueryToken:  allowQueryToken,
		queryWarningOnce: &sync.Once{},
	}
}

func (p TokenProvider) Check(request http.Request) SecurityProviderCheckResult {
	token := extractBearerToken(request)
	source := "Authorization header"

	if token == "" && request.URL.Query().Get("token") != "" {
		if !p.allowQueryToken {
			return SecurityProviderCheckResult{
				Success:         false,
				InternalMessage: "Token passed as URL parameter, but URL tokens are disabled (MAILCOW_EXPORTER_SECURITY_ALLOW_QUERY_TOKEN=0). Use 'Authorization: Bearer <token>'.",
				ExternalMessage: "Forbidden",
			}
		}
		token = request.URL.Query().Get("token")
		source = "?token= URL parameter"
		p.queryWarningOnce.Do(func() {
			logWarning("The exporter token is passed as ?token= URL parameter. URLs are written to access logs of reverse proxies; prefer 'authorization: { credentials: ... }' in the Prometheus scrape config and set MAILCOW_EXPORTER_SECURITY_ALLOW_QUERY_TOKEN=0.")
		})
	}

	if token == "" {
		return SecurityProviderCheckResult{
			Success:         false,
			InternalMessage: "No token provided through the Authorization header or the 'token' query parameter",
			ExternalMessage: "Forbidden",
		}
	}

	// Compare hashes in constant time: no timing side channel, and no
	// information about the token length.
	provided := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare(provided[:], p.tokenHash[:]) == 1 {
		return SecurityProviderCheckResult{Success: true}
	}

	// Never log or echo the provided or the expected token.
	return SecurityProviderCheckResult{
		Success:         false,
		InternalMessage: "Invalid token provided through " + source + " from " + clientAddress(request),
		ExternalMessage: "Forbidden",
	}
}

func (p TokenProvider) Usage() []string {
	return []string{
		"scrape_configs:",
		"  - job_name: 'mailcow'",
		"    scheme: https",
		"    authorization:",
		"      type: Bearer",
		"      credentials_file: /etc/prometheus/mailcow-exporter.token",
		"    static_configs:",
		"      - targets: ['mailcow-exporter-hostname:9099']",
	}
}

func extractBearerToken(request http.Request) string {
	headerValue := strings.TrimSpace(request.Header.Get("Authorization"))
	if len(headerValue) > 7 && strings.EqualFold(headerValue[:7], "bearer ") {
		return strings.TrimSpace(headerValue[7:])
	}
	return ""
}

func clientAddress(request http.Request) string {
	addr := request.RemoteAddr
	if fwd := request.Header.Get("X-Forwarded-For"); fwd != "" {
		// informational only (may be spoofed), sanitize for the log
		addr += " (X-Forwarded-For: " + strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f {
				return -1
			}
			return r
		}, truncate(fwd, 100)) + ")"
	}
	return addr
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
