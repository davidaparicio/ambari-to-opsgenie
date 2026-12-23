# Ambari to Opsgenie

<p align="center">
<img src="assets/img/a2o_logo.jpg" alt="Ambari-to-Opsgenie logo" title="Ambari-to-Opsgenie logo" />
</p>

[![CI](https://github.com/davidaparicio/ambari-to-opsgenie/actions/workflows/ci.yml/badge.svg)](https://github.com/davidaparicio/ambari-to-opsgenie/actions/workflows/ci.yml)
[![Docs](https://img.shields.io/badge/docs-current-brightgreen.svg)](https://pkg.go.dev/github.com/davidaparicio/ambari-to-opsgenie)
[![Go Report Card](https://goreportcard.com/badge/davidaparicio/ambari-to-opsgenie)](https://goreportcard.com/report/davidaparicio/ambari-to-opsgenie)
[![Github](https://img.shields.io/static/v1?label=github&logo=github&color=E24329&message=main&style=flat-square)](https://github.com/davidaparicio/ambari-to-opsgenie)
[![GitLab](https://img.shields.io/static/v1?label=gitlab&logo=gitlab&color=green&message=mirrored&style=flat-square)](https://gitlab.com/davidaparicio/ambari-to-opsgenie)
[![Froggit](https://img.shields.io/static/v1?label=froggit&logo=froggit&color=red&message=no&style=flat-square)](https://lab.frogg.it/davidaparicio/ambari-to-opsgenie)
[![License](https://img.shields.io/badge/license-MIT-blue.svg)](https://github.com/davidaparicio/ambari-to-opsgenie/blob/main/LICENSE.md)
[![FOSSA Status](https://app.fossa.com/api/projects/git%2Bgithub.com%2Fdavidaparicio%2Fambari-to-opsgenie.svg?type=shield)](https://app.fossa.com/projects/git%2Bgithub.com%2Fdavidaparicio%2Fambari-to-opsgenie?ref=badge_shield)
[![Maintenance](https://img.shields.io/maintenance/yes/2024.svg)]()
[![Twitter](https://img.shields.io/twitter/follow/dadideo.svg?style=social)](https://twitter.com/intent/follow?screen_name=dadideo)

[![Security Rating](https://sonarcloud.io/api/project_badges/measure?project=davidaparicio_ambari-to-opsgenie&metric=security_rating)](https://sonarcloud.io/summary/new_code?id=davidaparicio_ambari-to-opsgenie)
[![Vulnerabilities](https://sonarcloud.io/api/project_badges/measure?project=davidaparicio_ambari-to-opsgenie&metric=vulnerabilities)](https://sonarcloud.io/summary/new_code?id=davidaparicio_ambari-to-opsgenie)

This Go server forwards [Ambari](https://github.com/apache/ambari/blob/trunk/ambari-server/docs/api/v1/index.md) alerts to [OpsGenie](https://www.opsgenie.com/). 

Some extensions have been added like [Blinky](https://getblinky.io/) or [xbar](https://github.com/matryer/xbar) integration (for MacOS).

## Installation

You need [Go](https://go.dev/dl/) 1.26 or later, [sops](https://github.com/getsops/sops) and [age](https://github.com/FiloSottile/age). The private key stays in `secrets/`, which is ignored by git.

```bash
brew install go sops age && mkdir -p secrets
age-keygen -o secrets/age.key
```

### Configuration

Copy the example, and edit it with the correct information
```bash
cp configs/config.yaml.example configs/config.yaml
```

Then generate the encrypted configuration file, the only one read by the tool
```bash
sops --encrypt --age "$(age-keygen -y secrets/age.key)" configs/config.yaml > configs/config.enc.yaml
```

Both files are ignored by git. The fields with the `_unencrypted` suffix stay readable, don't put any secret in them.

## Usage

First, for in-flight decryption purposes, you need to specify your AGE private key, only, if it's not in ```secrets/age.key``` with this command

```bash
export SOPS_AGE_KEY_FILE="/TOCHANGETO/Your/Path/Of/Your/AGE/Private.key"
```


Then start the forwarder, from the root of the repository
```bash
make run # or go run ./cmd/cli
```

or compile it to `bin/ambari-to-opsgenie`
```bash
make compile
```

`make help` lists all the commands.

| Ambari state | Opsgenie |
|---|---|
| `CRITICAL` | open alert, P3 |
| `UNKNOWN` | open alert, P4 (an already open alert keeps its priority) |
| `WARNING` | open alert, P5 |
| `OK`, or no longer returned by the configured URL | alert closed |

A note is added when the state or the text changes. After a restart, the open alerts are found again with their `ambari` tag and their alias, so the Opsgenie API key needs the read access. The heartbeat stops after two consecutive failures to read Ambari.

On `SIGTERM` or Ctrl+C, the current alert is finished before stopping, for 10 seconds at most. The open alerts stay open in Opsgenie. A second signal stops immediately.

For Mac OS, [xbar](https://github.com/matryer/xbar)+[Blinky](https://getblinky.io/) integrations inside the script ```scripts/xbar_alert.5m.sh``` (change the paths in it)

or manually with
```bash
go run ./cmd/xbar
```

If needed, you can run a very simple mockserver of Ambari, also from the root of the repository
```bash
make mockserver # or go run ./cmd/mockserver
```

It answers on `http://localhost:1337/200`, `/200/warning`, `/200/critical`, `/403` and `/500`. Use one of these URLs as `url_unencrypted` in the configuration.

## Contribute

Works on my machine - and yours ! Spin up pre-configured, standardized dev environments of this repository, by clicking on the button below.

[![Open in Gitpod](https://gitpod.io/button/open-in-gitpod.svg)](https://gitpod.io/#/https://github.com/davidaparicio/ambari-to-opsgenie)

Pull requests are welcome. For major changes, please open an issue first to discuss what you would like to change.

Please make sure to update tests as appropriate.

## License
Licensed under the [MIT License](LICENSE.md).

If needed some help,  there are a ["Licenses 101" by FOSSA](https://fossa.com/blog/open-source-licenses-101-mit-license/), a [Snyk explanation](https://snyk.io/learn/what-is-mit-license/)
of MIT license and a [French conference talk](https://www.youtube.com/watch?v=8WwTe0vLhgc) by [Jean-Michael Legait](https://twitter.com/jmlegait) about licenses.


[//]: # (https://www.makeareadme.com/)
