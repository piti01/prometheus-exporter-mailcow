package mailcowApi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRedirectToOtherHostDoesNotLeakApiKey(t *testing.T) {
	var leaked atomic.Value
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("X-Api-Key"))
		w.Write([]byte("[]"))
	}))
	defer evil.Close()

	mailcow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer mailcow.Close()

	// httptest servers share 127.0.0.1 but differ in port -> different host
	api := NewMailcowApiClient("http", strings.TrimPrefix(mailcow.URL, "http://"), "TOPSECRET")
	var out []interface{}
	if err := api.Get("api/v1/get/domain/all", &out); err == nil {
		t.Fatal("redirect to another host must fail")
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Fatalf("API key leaked to redirect target: %q", v)
	}
}

func TestErrorBodyIsTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte(strings.Repeat("x", 10000)))
	}))
	defer srv.Close()
	api := NewMailcowApiClient("http", strings.TrimPrefix(srv.URL, "http://"), "k")
	_, err := api.GetRaw("api/v1/get/domain/all")
	if err == nil || len(err.Error()) > 1000 {
		t.Fatalf("error not truncated: %d bytes", len(err.Error()))
	}
}

func TestMailcowErrorObjectIsAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"type":"error","msg":"authentication failed"}`))
	}))
	defer srv.Close()
	api := NewMailcowApiClient("http", strings.TrimPrefix(srv.URL, "http://"), "k")
	if _, err := api.GetRaw("api/v1/get/logs/postfix/10"); err == nil {
		t.Fatal("mailcow error object must be reported as error")
	}
	if api.Success["api/v1/get/logs/postfix/10"].Value {
		t.Fatal("success must be false")
	}
}
