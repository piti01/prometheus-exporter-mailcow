# Changelog

* [CHANGELOG](./CHANGELOG.md)
* [LICENSE](./LICENSE)
* [README](./README.md)
* [CONTRIBUTING](./CONTRIBUTING.md)

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]
### Added
* New `MailFlow` provider: background polling of the postfix log, rspamd history and ratelimit log with
  counters and a sliding window (default 72h) for deliveries (sent/bounced/deferred/expired, inbound/outbound),
  rspamd actions per direction, SMTP rejects, SMTP AUTH failures and logins, ratelimit hits and top-K lists of
  senders, recipients and accounts (incl. accounts with many distinct login IPs). Addresses can be masked or
  reduced to the domain (`MAILCOW_EXPORTER_MAILFLOW_ADDRESS_MODE`).
* `MAILCOW_EXPORTER_SECURITY_ALLOW_QUERY_TOKEN=0` to only accept the token via `Authorization: Bearer`.
* Optional HTTPS listener (`--tls-cert`, `--tls-key`).

### Security
* API key and token are no longer written to the log (startup config, usage hint, failed authentication).
* Failed authentication no longer echoes the provided token; tokens are compared in constant time.
* The API client no longer follows redirects to other hosts or from HTTPS to HTTP (the `X-Api-Key` header was
  forwarded to the redirect target before), enforces TLS >= 1.2, a 30 s timeout and a 64 MiB response limit,
  and truncates response bodies in error messages.
* Label values from mail data are sanitized; invalid UTF-8 in a sender/recipient address could previously make
  scrapes fail.
* HTTP server with read/write timeouts, header size limit, GET/HEAD only; scrapes are serialized.
* Docker image runs as an unprivileged user and is based on `scratch` (no OS packages).
* `github.com/klauspost/compress` updated to v1.20.2 (GO-2026-6865, panic on two-block frames); the minimum Go version
  of the module is now 1.25 as required by that release.
* Built with Go 1.27 (`toolchain go1.27.4`); Go 1.23 has been out of support since August 2025.
* CI runs `gofmt`, `go vet`, `staticcheck`, `govulncheck` and the tests before the image is built; images are
  pushed to the registry of the repository itself (works for forks), with SBOM and provenance. Dependabot enabled.

### Fixed
* The Rspamd provider exposed all values as 0 when the API call failed. Because these values are cumulative,
  `increase()`/`rate()` treated the drop as a counter reset and counted the whole total again.

### Changed
* Recipient/sender labels of `mailcow_quarantine_*` and `mailcow_mailq` are lower-cased; an empty sender is `<>`.

## [2.1.0] - 2025-11-27
### Added
* It is now possible to only collect a subset of metrics by using `MAILCOW_EXPORTER_ACTIVE_PROVIDERS` / `--providers`.
  This can be useful for larger mailservers with many mailboxes.
* The `Authorization: Bearer *` Header can now be used for authentication in place of the `?token=`
  query parameter.

### Docker Images
* `ghcr.io/mailcow/prometheus-exporter:2`
* `ghcr.io/mailcow/prometheus-exporter:2.1`
* `ghcr.io/mailcow/prometheus-exporter:2.1.0`

## [2.0.1] - 2025-03-12
### Fixed
* Fixed accidentally publishing windows/arm64 binary as windows/amd64

## [2.0.0] - 2025-03-12

With this release, `mailcow-exporter` becomes part of the official mailcow organization, which
means some things are renamed. Also, a bit of modernization was done on the codebase.

### Breaking Changes
* In order to simplify usage and prevent security issues, configuration can no longer
  be provided as URL parameters - it must be set either through environment variables
  or CLI flags when starting the exporter.
* The exporter now uses a token to secure access by default. See the README for the new
  recommended setup.
* The following CLI flags have been renamed:
  * `--defaultHost` is now `--host`
  * `--apikey` is now `--api-key`
* Docker images have moved from dockerhub to `ghcr.io/mailcow/prometheus-exporter`


When previously using the following prometheus config:

```yaml
scrape_configs:
  - job_name: 'mailcow'
    static_configs:
      - targets: ['mailcow-exporter-hostname:9099']
    params:
      host: ['mail.mycompany.com']
      apiKey: ['abc123']
```

You must now start the exporter either with `--host=mail.mycompany.com` and `--api-key=abc123`
or `MAILCOW_EXPORTER_HOST=mail.mycompany.com` and `MAILCOW_EXPORTER_API_KEY=abc123`. The
prometheus config can be reduced to the following:

```yaml
scrape_configs:
  - job_name: 'mailcow'
    static_configs:
      - targets: ['mailcow-exporter-hostname:9099']
    params:
      token: ['abc123']   # Please read the section about token authentication in the README
```


### Added
* `--scheme` can now be provided via CLI flag

### Docker images
- `ghcr.io/mailcow/prometheus-exporter:2`
- `ghcr.io/mailcow/prometheus-exporter:2.0`
- `ghcr.io/mailcow/prometheus-exporter:2.0.0`

## [1.4.0] - 2023-12-07
### Added
* Command line options `-defaultHost`, `-apikey`, `-listen` can now be set by environment variables
  `MAILCOW_EXPORTER_HOST`, `MAILCOW_EXPORTER_API_KEY`, `MAILCOW_EXPORTER_LISTEN`

## [1.3.1] - 2021-07-14
### Fixed
* A recent version of mailcow changed the type of a property from a string to an int. This
  release adds support for newer mailcow versions returning an int while preserving functionality
  on older mailcow versions that return a string.

## [1.3.0] - 2021-05-18
### Added
* New `scheme` option to allow API requests via http. (Thank you [maximbaz](https://github.com/maximbaz))

## [1.2.0] - 2020-09-06
### Added
* New rspamd metrics. Requires an up-to-date mailcow version as it uses a brand new API endpoint.

## [1.1.3] - 2020-09-06
### Fixed
* Errors in single providers will no longer translate to errors in the whole exporter.
  Instead, the new `mailcow_exporter_success` and `mailcow_api_success` metrics will then
  be set to 0. This is done to make the exporter provide metrics, even if parts of it fail.

## [1.1.2] - 2020-09-05
### Fixed
* non-200 API responses (such as authorization errors) no longer throw an obscure JSON
  marshalling error, but a more helpful message. In general, API error messages contain
  a lot more information now, which makes finding issues in ones setup easier.

## [1.1.1] - 2020-09-05
### Fixed
* `mailcow_container_start` accidentally reported a static value

## [1.1.0] - 2020-09-05
### Added
* Meta information about the mailcow API requests
* Container information
* Help texts
