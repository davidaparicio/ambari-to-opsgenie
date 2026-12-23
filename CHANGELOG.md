# Changelog
All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]
### Added
- CI with GitHub Actions: tests and govulncheck
- Graceful shutdown on SIGTERM and SIGINT

### Changed
- The heartbeat stops when Ambari can't be read (two consecutive failures)
- The Opsgenie priority follows the Ambari state, and `UNKNOWN` alerts are forwarded (P4)
- Alerts no longer returned by Ambari (removed or in maintenance) are closed
- Alerts have an alias and the `ambari` tag, to avoid duplicates and to find them again after a restart
- Notes are added only when the state or the text changes
- Upgrade the dependencies with known vulnerabilities, Go 1.26 is now required
- Migrate from go.mozilla.org/sops/v3 to [github.com/getsops/sops/v3](https://github.com/getsops/sops/issues/1246)

### Fixed
- Crash when the status of an Opsgenie request can't be retrieved
- HTTPS connection to Ambari when the URL has a port
- No timeout on the Ambari and Opsgenie requests
- Connection leak at each Ambari poll
- Crash with a missing or invalid interval, now reported as a config error
- Useless comment after closing an alert
- Broken Makefile targets, GoReleaser config (now v2) and README instructions

## [0.1.0] - 2023-08-11
### Changed
- Refactoring and fit to the [Standard Go Project Layout](https://github.com/golang-standards/project-layout)
- Use with wisdom, the best data structure for the [config](https://david-yappeter.medium.com/golang-pass-by-value-vs-pass-by-reference-e48aac8b2716)[²](https://go101.org/article/pointer.html)
- Robustness with the usage of Go context

## [0.0.4] - 2023-07-30
### Changed
- Upgrade all dependencies to the latest version
- Read carefully the next migration [go.mozilla.org/sops/v3](https://github.com/getsops/sops/issues/1246)->[github.com/getsops/sops](https://github.com/getsops/sops)

## [0.0.3] - 2021-01-08
### Added
- Encrypt password with [go.mozilla.org/sops/v3](github.com/mozilla/sops)
- Enable GoReleaser
- Unit tests

## [0.0.2] - 2021-01-08
### Changed
- Upgrade all dependencies to the latest version

## [0.0.1] - 2020-11-04
### Changed
- Migrate Go Modules to v2+