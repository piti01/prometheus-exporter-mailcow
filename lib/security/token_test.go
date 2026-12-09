package security

import (
	"net/http/httptest"
	"strings"
	"testing"
)

const secret = "s3cr3t-token-0123456789abcdef"

func TestTokenHeaderAndQuery(t *testing.T) {
	p := NewTokenProvider(secret, true)

	r := httptest.NewRequest("GET", "/metrics", nil)
	r.Header.Set("Authorization", "Bearer "+secret)
	if !p.Check(*r).Success {
		t.Error("valid bearer token rejected")
	}
	r = httptest.NewRequest("GET", "/metrics?token="+secret, nil)
	if !p.Check(*r).Success {
		t.Error("valid query token rejected")
	}
	r = httptest.NewRequest("GET", "/metrics", nil)
	if p.Check(*r).Success {
		t.Error("missing token accepted")
	}
}

func TestQueryTokenCanBeDisabled(t *testing.T) {
	p := NewTokenProvider(secret, false)
	r := httptest.NewRequest("GET", "/metrics?token="+secret, nil)
	if p.Check(*r).Success {
		t.Error("query token accepted although disabled")
	}
}

func TestInvalidTokenIsNeverEchoedOrLogged(t *testing.T) {
	p := NewTokenProvider(secret, true)
	provided := "attacker-guess-<script>"
	r := httptest.NewRequest("GET", "/metrics", nil)
	r.Header.Set("Authorization", "Bearer "+provided)
	res := p.Check(*r)
	if res.Success {
		t.Fatal("invalid token accepted")
	}
	for _, msg := range []string{res.ExternalMessage, res.InternalMessage} {
		if strings.Contains(msg, provided) || strings.Contains(msg, secret) {
			t.Errorf("token leaked in message: %q", msg)
		}
	}
	if strings.Contains(strings.Join(p.Usage(), "\n"), secret) {
		t.Error("usage output contains the token")
	}
}
