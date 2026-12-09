package config

import "testing"

func TestRedactSecrets(t *testing.T) {
	c := Config{ApiKey: "AAAA-BBBB", SecurityToken: "tok", Host: "mail.example.org"}
	if c.Redact(ApiKey) == "AAAA-BBBB" || c.Redact(SecurityToken) == "tok" {
		t.Fatal("secrets must be redacted")
	}
	if c.Redact(Host) != "mail.example.org" {
		t.Fatal("non-secret values must be shown")
	}
}
