package security

import (
	"log"
	"net/http"

	"github.com/mailcow/prometheus-exporter/lib/config"
)

type SecurityProviderCheckResult struct {
	Success         bool
	ExternalMessage string
	InternalMessage string
}

type SecurityProvider interface {
	Check(request http.Request) SecurityProviderCheckResult
	Usage() []string
}

func logWarning(lines ...string) {
	log.Printf("[WARNING]")
	for _, l := range lines {
		log.Printf("[WARNING] %s", l)
	}
	log.Printf("[WARNING]")
}

func GetSecurityProvider(conf config.Config) SecurityProvider {
	if conf[config.SecurityInsecureDisableAccessProtection] == "1" {
		logWarning(
			"Access protection is disabled. This may expose private information to",
			"unwanted access. Be sure to add access protection in front of the exporter",
			"or only use it internally without access protection.",
		)
		return NoopProvider{}
	}

	token := conf[config.SecurityToken]
	if token == "" {
		logWarning(
			"No MAILCOW_EXPORTER_SECURITY_TOKEN set: the mailcow API key is reused as scrape token.",
			"Anybody who can read the Prometheus config or a proxy access log then holds an admin API key.",
			"Set a separate random token (e.g. `openssl rand -hex 32`) via --security-token / MAILCOW_EXPORTER_SECURITY_TOKEN.",
		)
		token = conf[config.ApiKey]
	} else if token == conf[config.ApiKey] {
		logWarning("MAILCOW_EXPORTER_SECURITY_TOKEN equals the mailcow API key. Use a separate random token.")
	}
	if len(token) < 24 {
		logWarning("The scrape token is shorter than 24 characters. Use a long random token.")
	}

	return NewTokenProvider(token, conf[config.SecurityAllowQueryToken] != "0")
}
