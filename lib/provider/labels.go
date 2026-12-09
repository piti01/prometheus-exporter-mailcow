package provider

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxLabelRunes bounds the length of label values derived from external data
// (mail addresses, user names). RFC 5321 limits a path to 256 octets.
const maxLabelRunes = 254

// SanitizeLabel turns an arbitrary, possibly attacker-controlled string into a
// safe Prometheus label value.
//
// client_golang panics in WithLabelValues when a label value is not valid
// UTF-8. Mail addresses in queues, quarantine entries and logs are supplied by
// remote senders, so without this a single crafted address could break every
// scrape. Control characters are stripped and the length is capped so a label
// cannot be abused to blow up the exposition format or the TSDB index.
func SanitizeLabel(value string) string {
	if !utf8.ValidString(value) {
		value = strings.ToValidUTF8(value, "�")
	}

	var b strings.Builder
	b.Grow(len(value))
	runes := 0
	for _, r := range value {
		if unicode.IsControl(r) {
			continue
		}
		if runes >= maxLabelRunes {
			break
		}
		b.WriteRune(r)
		runes++
	}

	return strings.TrimSpace(b.String())
}

// AddressMode controls how mail addresses and user names are exposed in labels.
type AddressMode string

const (
	// AddressModeFull exposes the complete address (default).
	AddressModeFull AddressMode = "full"
	// AddressModeMask keeps the first character of the local part and the domain: "j***@example.org".
	AddressModeMask AddressMode = "mask"
	// AddressModeDomain only exposes the domain part: "example.org".
	AddressModeDomain AddressMode = "domain"
)

// ParseAddressMode returns the mode for a config value and whether it was valid.
func ParseAddressMode(value string) (AddressMode, bool) {
	switch AddressMode(strings.ToLower(strings.TrimSpace(value))) {
	case AddressModeFull:
		return AddressModeFull, true
	case AddressModeMask:
		return AddressModeMask, true
	case AddressModeDomain:
		return AddressModeDomain, true
	}
	return AddressModeFull, false
}

// NormalizeAddress lower-cases and sanitizes an address and strips angle
// brackets. An empty address (the null sender of bounces) becomes "<>".
func NormalizeAddress(address string) string {
	a := strings.TrimSpace(address)
	a = strings.TrimPrefix(a, "<")
	a = strings.TrimSuffix(a, ">")
	a = SanitizeLabel(strings.ToLower(a))
	if a == "" {
		return "<>"
	}
	return a
}

// ApplyAddressMode reduces a normalized address according to the mode.
func ApplyAddressMode(address string, mode AddressMode) string {
	if address == "<>" || mode == AddressModeFull || mode == "" {
		return address
	}

	at := strings.LastIndex(address, "@")
	if at < 0 {
		// Not an address (e.g. a plain user name): never leak it in reduced modes.
		if mode == AddressModeDomain {
			return "<no-domain>"
		}
		return maskLocal(address)
	}

	local, domain := address[:at], address[at+1:]
	if mode == AddressModeDomain {
		return domain
	}
	return maskLocal(local) + "@" + domain
}

func maskLocal(local string) string {
	r, size := utf8.DecodeRuneInString(local)
	if size == 0 {
		return "***"
	}
	return string(r) + "***"
}
