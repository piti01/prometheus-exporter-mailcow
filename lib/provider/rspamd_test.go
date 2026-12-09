package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mailcow/prometheus-exporter/lib/mailcowApi"
)

func TestRspamdExposesNothingOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	api := mailcowApi.NewMailcowApiClient("http", strings.TrimPrefix(srv.URL, "http://"), "k")

	cols, err := Rspamd{}.Provide(api)
	if err == nil {
		t.Fatal("expected error")
	}
	out, _ := collectAndFormat(collectorsOf(cols))
	if strings.Contains(out, "mailcow_rspamd_scanned") {
		t.Fatalf("must not expose 0 values on failure (breaks increase()):\n%s", out)
	}
}
