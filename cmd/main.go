package main

import (
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mailcow/prometheus-exporter/lib/config"
	"github.com/mailcow/prometheus-exporter/lib/mailcowApi"
	"github.com/mailcow/prometheus-exporter/lib/provider"
	"github.com/mailcow/prometheus-exporter/lib/security"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func collectMetrics(providers []provider.Provider, conf config.Config) *prometheus.Registry {
	apiClient := mailcowApi.NewMailcowApiClient(
		conf[config.Scheme],
		conf[config.Host],
		conf[config.ApiKey],
	)

	success := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name:        "mailcow_exporter_success",
		ConstLabels: map[string]string{"host": conf[config.Host]},
	}, []string{"provider"})

	registry := prometheus.NewRegistry()
	registry.Register(success)

	for _, p := range providers {
		providerSuccess := true
		collectors, err := p.Provide(apiClient)
		if err != nil {
			providerSuccess = false
			log.Printf(
				"Error while updating metrics of %T:\n%s",
				p,
				err.Error(),
			)
		}

		for _, collector := range collectors {
			err = registry.Register(collector)
			if err != nil {
				providerSuccess = false
				log.Printf(
					"Error while updating metrics of %T:\n%s",
					p,
					err.Error(),
				)
			}
		}

		if providerSuccess {
			success.WithLabelValues(fmt.Sprintf("%T", p)).Set(1.0)
		} else {
			success.WithLabelValues(fmt.Sprintf("%T", p)).Set(0.0)
		}
	}

	return registry
}

func mailFlowOptions(conf config.Config) (provider.MailFlowOptions, error) {
	opts := provider.DefaultMailFlowOptions()
	var err error
	if opts.Window, err = time.ParseDuration(conf[config.MailFlowWindow]); err != nil {
		return opts, fmt.Errorf("invalid mailflow window: %w", err)
	}
	if opts.PollInterval, err = time.ParseDuration(conf[config.MailFlowPollInterval]); err != nil {
		return opts, fmt.Errorf("invalid mailflow poll interval: %w", err)
	}
	if opts.TopK, err = strconv.Atoi(conf[config.MailFlowTopK]); err != nil {
		return opts, fmt.Errorf("invalid mailflow top-k: %w", err)
	}
	if opts.MaxEvents, err = strconv.Atoi(conf[config.MailFlowMaxEvents]); err != nil {
		return opts, fmt.Errorf("invalid mailflow max events: %w", err)
	}
	if opts.PostfixLines, err = strconv.Atoi(conf[config.MailFlowPostfixLines]); err != nil {
		return opts, fmt.Errorf("invalid mailflow postfix lines: %w", err)
	}
	if opts.RspamdRows, err = strconv.Atoi(conf[config.MailFlowRspamdRows]); err != nil {
		return opts, fmt.Errorf("invalid mailflow rspamd rows: %w", err)
	}
	mode, ok := provider.ParseAddressMode(conf[config.MailFlowAddressMode])
	if !ok {
		return opts, fmt.Errorf("invalid mailflow address mode %q (full, mask, domain)", conf[config.MailFlowAddressMode])
	}
	opts.AddressMode = mode
	return opts, nil
}

func main() {
	conf, confSource, confItems := config.GetConfig()
	securityProvider := security.GetSecurityProvider(conf)

	mfOpts, err := mailFlowOptions(conf)
	if err != nil {
		log.Fatalf("Error in MailFlow configuration: %s", err.Error())
	}
	if err := provider.ConfigureMailFlow(mfOpts); err != nil {
		log.Fatalf("Error in MailFlow configuration: %s", err.Error())
	}

	providers, err := provider.GetProviders(strings.Split(conf[config.Providers], ","))
	if err != nil {
		log.Fatalf("Error while initializing providers: %s", err.Error())
	}

	printConfig(conf, confSource, confItems, providers, securityProvider)

	// Serialize scrapes: every scrape triggers several mailcow API calls, so
	// parallel requests would multiply the load on the mail server.
	var scrapeMu sync.Mutex

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("X-Content-Type-Options", "nosniff")
		response.Header().Set("Cache-Control", "no-store")

		if request.Method != http.MethodGet && request.Method != http.MethodHead {
			response.Header().Set("Allow", "GET, HEAD")
			http.Error(response, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}

		checkResult := securityProvider.Check(*request)
		if !checkResult.Success {
			log.Printf("[ERROR] Security provider %T rejected %s %s: %s", securityProvider, request.Method, request.URL.Path, checkResult.InternalMessage)
			http.Error(response, checkResult.ExternalMessage, http.StatusForbidden)
			return
		}

		scrapeMu.Lock()
		registry := collectMetrics(providers, conf)
		scrapeMu.Unlock()

		promhttp.HandlerFor(
			registry,
			promhttp.HandlerOpts{},
		).ServeHTTP(response, request)
	})

	server := &http.Server{
		Addr:              conf[config.Listen],
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	certFile, keyFile := conf[config.ListenTLSCert], conf[config.ListenTLSKey]
	if certFile != "" || keyFile != "" {
		if certFile == "" || keyFile == "" {
			log.Fatalf("Both --tls-cert and --tls-key must be set to enable TLS")
		}
		log.Printf("Starting to listen on %s (TLS)", conf[config.Listen])
		log.Fatal(server.ListenAndServeTLS(certFile, keyFile))
	}

	log.Printf("Starting to listen on %s", conf[config.Listen])
	log.Fatal(server.ListenAndServe())
}

func printConfig(
	config config.Config,
	confSource config.ConfigSource,
	confItems map[config.ConfigKey]config.ConfigItem,
	providers []provider.Provider,
	securityProvider security.SecurityProvider,
) {
	log.Printf("\n")
	log.Printf("Starting with configuration:")
	for key := range config {
		log.Printf("\t%s:\t\"%s\"", key, config.Redact(key))
		log.Printf("\t\t ↳ %s", confSource[key])
		log.Printf("\t\t %s", confItems[key].Help)
		log.Printf("\t\t ↳ ENV: %s", confItems[key].EnvVar)
		log.Printf("\t\t ↳ CLI: %s", confItems[key].CliFlag)
		log.Printf("\n")
	}

	log.Printf("\n")
	log.Printf("Security: %T", securityProvider)
	for _, line := range securityProvider.Usage() {
		log.Printf("\t%s", line)
	}
	log.Printf("\n")
	log.Printf("Providers:")
	for _, p := range providers {
		log.Printf("\t%s", p.Name())
	}

	log.Printf("\n")
}
