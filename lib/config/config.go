package config

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/mailcow/prometheus-exporter/lib/provider"
)

type ConfigKey string

const (
	Scheme                                  ConfigKey = "scheme"
	Host                                    ConfigKey = "host"
	ApiKey                                  ConfigKey = "apiKey"
	Listen                                  ConfigKey = "listen"
	SecurityToken                           ConfigKey = "securityToken"
	SecurityInsecureDisableAccessProtection ConfigKey = "securityInsecureDisableAccessProtection"
	Providers                               ConfigKey = "providers"
	SecurityAllowQueryToken                 ConfigKey = "securityAllowQueryToken"
	ListenTLSCert                           ConfigKey = "tlsCert"
	ListenTLSKey                            ConfigKey = "tlsKey"
	MailFlowWindow                          ConfigKey = "mailflowWindow"
	MailFlowPollInterval                    ConfigKey = "mailflowPollInterval"
	MailFlowTopK                            ConfigKey = "mailflowTopK"
	MailFlowAddressMode                     ConfigKey = "mailflowAddressMode"
	MailFlowMaxEvents                       ConfigKey = "mailflowMaxEvents"
	MailFlowPostfixLines                    ConfigKey = "mailflowPostfixLines"
	MailFlowRspamdRows                      ConfigKey = "mailflowRspamdRows"
)

type Config map[ConfigKey]string
type ConfigSource map[ConfigKey]string
type ConfigItem struct {
	EnvVar   string
	Help     string
	CliFlag  string
	Default  string
	Required bool
	// Secret values are never printed.
	Secret bool
}

// Redact returns the value of key safe for logging.
func (c Config) Redact(key ConfigKey) string {
	if item, ok := configItems[key]; ok && item.Secret && c[key] != "" {
		return "***redacted***"
	}
	return c[key]
}

var (
	configItems = map[ConfigKey]ConfigItem{
		Scheme: ConfigItem{
			EnvVar:  "MAILCOW_EXPORTER_SCHEME",
			CliFlag: "scheme",
			Default: "https",
			Help:    "The Scheme used to access the mailcow API (http/https)",
		},
		Host: ConfigItem{
			EnvVar:   "MAILCOW_EXPORTER_HOST",
			CliFlag:  "host",
			Required: true,
			Help:     "The hostname of the mailcow instance",
		},
		ApiKey: ConfigItem{
			EnvVar:   "MAILCOW_EXPORTER_API_KEY",
			CliFlag:  "api-key",
			Required: true,
			Secret:   true,
			Help:     "The API Key used to access mailcow. A read-only API key is sufficient and strongly recommended",
		},
		Listen: ConfigItem{
			EnvVar:  "MAILCOW_EXPORTER_LISTEN",
			CliFlag: "listen",
			Default: ":9099",
			Help:    "Hostname and port the exporter listens on",
		},
		SecurityToken: ConfigItem{
			EnvVar:  "MAILCOW_EXPORTER_SECURITY_TOKEN",
			CliFlag: "security-token",
			Secret:  true,
			Help:    "The token that must be provided through the ?token=... URL parameter when accessing the exporter.\nThis defaults to the mailcow API Token if nothing is provided.",
		},
		SecurityInsecureDisableAccessProtection: ConfigItem{
			EnvVar:  "MAILCOW_EXPORTER_SECURITY_DISABLE_ACCESS_PROTECTION",
			CliFlag: "security-insecure-disable-access-protection",
			Default: "0",
			Help:    "Disables access protection for the exporter if set to 1.\nThis may expose sensitive information if no other security precautions are used",
		},
		Providers: {
			EnvVar:  "MAILCOW_EXPORTER_ACTIVE_PROVIDERS",
			CliFlag: "providers",
			Default: strings.Join(provider.ProviderNames(), ","),
			Help:    "Comma separated list of active providers. By default, all providers are active",
		},
		SecurityAllowQueryToken: {
			EnvVar:  "MAILCOW_EXPORTER_SECURITY_ALLOW_QUERY_TOKEN",
			CliFlag: "security-allow-query-token",
			Default: "1",
			Help:    "Accept the token as ?token= URL parameter (1) or only via 'Authorization: Bearer' header (0).\nURL tokens end up in access logs; 0 is recommended",
		},
		ListenTLSCert: {
			EnvVar:  "MAILCOW_EXPORTER_TLS_CERT",
			CliFlag: "tls-cert",
			Help:    "Path to a TLS certificate. If set together with --tls-key, the exporter serves HTTPS itself",
		},
		ListenTLSKey: {
			EnvVar:  "MAILCOW_EXPORTER_TLS_KEY",
			CliFlag: "tls-key",
			Help:    "Path to the TLS private key for --tls-cert",
		},
		MailFlowWindow: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_WINDOW",
			CliFlag: "mailflow-window",
			Default: "72h",
			Help:    "Sliding window for mailcow_mailflow_window_* and mailcow_mailflow_top_* metrics (1h-744h)",
		},
		MailFlowPollInterval: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_POLL_INTERVAL",
			CliFlag: "mailflow-poll-interval",
			Default: "60s",
			Help:    "How often the MailFlow provider reads the mailcow logs (15s-1h)",
		},
		MailFlowTopK: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_TOPK",
			CliFlag: "mailflow-topk",
			Default: "5",
			Help:    "Number of entries in the MailFlow top lists (0 disables lists containing addresses)",
		},
		MailFlowAddressMode: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_ADDRESS_MODE",
			CliFlag: "mailflow-address-mode",
			Default: "full",
			Help:    "How addresses appear in MailFlow top lists: full, mask (j***@example.org) or domain (example.org)",
		},
		MailFlowMaxEvents: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_MAX_EVENTS",
			CliFlag: "mailflow-max-events",
			Default: "200000",
			Help:    "Upper bound of events kept in memory per event type",
		},
		MailFlowPostfixLines: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_POSTFIX_LINES",
			CliFlag: "mailflow-postfix-lines",
			Default: "2000",
			Help:    "Postfix log lines fetched per poll (the first poll fetches up to 10000)",
		},
		MailFlowRspamdRows: {
			EnvVar:  "MAILCOW_EXPORTER_MAILFLOW_RSPAMD_ROWS",
			CliFlag: "mailflow-rspamd-rows",
			Default: "1000",
			Help:    "Rspamd history rows fetched per poll (mailcow keeps 1000 by default)",
		},
	}
)

func GetConfig() (Config, ConfigSource, map[ConfigKey]ConfigItem) {
	// Gather flags
	flagValues := map[ConfigKey]*string{}
	for key, configItem := range configItems {
		flagValues[key] = flag.String(
			configItem.CliFlag,
			"",
			buildHelpString(configItem),
		)
	}

	// Parse Flags
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage of %s:\n", os.Args[0])
		fmt.Fprintf(os.Stderr, "Precedence of config vars: CLI flag overrides environment variable overrides default value")
		fmt.Fprintf(os.Stderr, "\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	config := Config{}
	configSource := ConfigSource{}
	// Apply default values to config
	for key, configItem := range configItems {
		config[key] = configItem.Default
		configSource[key] = "default value"
	}

	// Apply environment variables to config
	for key, configItem := range configItems {
		env := os.Getenv(configItem.EnvVar)
		if env != "" {
			config[key] = env
			configSource[key] = fmt.Sprintf("env %s", configItem.EnvVar)
		}
	}

	// Apply flags to config
	for key := range configItems {
		if *flagValues[key] != "" {
			config[key] = *flagValues[key]
			configSource[key] = fmt.Sprintf("CLI: --%s", configItems[key].CliFlag)
		}
	}

	validationErrors := []string{}
	for key, configItem := range configItems {
		if configItem.Required && config[key] == "" {
			validationErrors = append(validationErrors, buildValidationError(key, configItem))
		}
	}
	if len(validationErrors) > 0 {
		log.Fatalf("Configuration validation errors:\n\t%s", strings.Join(validationErrors, "\n\t"))
	}

	return config, configSource, configItems
}

func buildHelpString(item ConfigItem) string {
	additions := []string{}

	if item.Default != "" {
		additions = append(additions, fmt.Sprintf("default:  \"%s\"", item.Default))
	}
	if item.EnvVar != "" {
		env := os.Getenv(item.EnvVar)
		if item.Secret && env != "" {
			env = "***redacted***"
		}
		additions = append(additions, fmt.Sprintf("env:      %s=\"%s\"", item.EnvVar, env))
	}
	additions = append(additions, fmt.Sprintf("CLI:      --%s", item.CliFlag))
	if item.Required {
		additions = append(additions, "[required]")
	}

	help := item.Help
	for _, addition := range additions {
		help += fmt.Sprintf("\n\t%s", addition)
	}

	return help
}

func buildValidationError(key ConfigKey, item ConfigItem) string {
	methods := []string{}
	if item.EnvVar != "" {
		methods = append(methods, fmt.Sprintf("env: %s", item.EnvVar))
	}
	if item.CliFlag != "" {
		methods = append(methods, fmt.Sprintf("cli: --%s", item.CliFlag))
	}

	return fmt.Sprintf("%s: required. Provide it with one of the following methods: %s", key, strings.Join(methods, ", "))
}
