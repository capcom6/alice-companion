<a id="readme-top"></a>

<!-- PROJECT SHIELDS -->
[![Contributors][contributors-shield]][contributors-url]
[![Forks][forks-shield]][forks-url]
[![Stargazers][stars-shield]][stars-url]
[![Issues][issues-shield]][issues-url]
[![Apache License][license-shield]][license-url]
[![Go][go-shield]][go-url]

<!-- PROJECT LOGO -->
<br />
<div align="center">
  <a href="https://github.com/capcom6/alice-companion">
    <img src="https://raw.githubusercontent.com/golang-samples/gopher-vector/master/gopher.png" alt="Logo" width="120" height="120">
  </a>

<h3 align="center">alice-companion</h3>

  <p align="center">
    Go backend for an Alice voice skill — LLM dialog with persona, Yandex TTS shaping, cross-session memory, and guarded smart-home control with instant fallback.
    <br />
    <a href="https://github.com/capcom6/alice-companion"><strong>Explore the docs »</strong></a>
    <br />
    <br />
    <a href="https://github.com/capcom6/alice-companion/issues">Report Bug</a>
    ·
    <a href="https://github.com/capcom6/alice-companion/issues">Request Feature</a>
  </p>
</div>



<!-- TABLE OF CONTENTS -->
- [About The Project](#about-the-project)
  - [Features](#features)
  - [Built With](#built-with)
- [Getting Started](#getting-started)
  - [Prerequisites](#prerequisites)
  - [Installation](#installation)
- [Usage](#usage)
  - [Cross-session memory](#cross-session-memory)
  - [Smart-home control](#smart-home-control)
- [Configuration](#configuration)
  - [Alice webhook URL](#alice-webhook-url)
- [Roadmap](#roadmap)
- [Contributing](#contributing)
- [License](#license)
- [Contact](#contact)
- [Acknowledgments](#acknowledgments)



<!-- ABOUT THE PROJECT -->
## About The Project

alice-companion is a Go service that answers Alice Dialogs webhooks. Each turn runs a short persona dialog: authorized sessions call an OpenAI-compatible LLM under a wall-clock deadline with user facts and recent context recalled from SQLite, replies are stripped and shaped for Yandex TTS, and any failure falls back instantly to a greeting or echo so the skill never stalls. Allowlisted users can also ask the assistant to switch smart-home devices on or off or set their brightness; the spoken answer is always a deterministic post-action report, never a second model completion.

It ships with:

* `POST /api/v1/alice/webhook` authenticated by a shared secret in the URL `key` parameter.
* LLM dialog with configurable persona, short-term dialog history, persistent cross-session memory, guarded Yandex Smart Home device control for allowlisted users, and fallback-only mode when no API key is set.
* SQLite persistence (pure-Go driver) with Goose migrations.
* HTTP server on Fiber with dependency injection via Uber Fx, OpenAPI docs, and health endpoints.
* CLI commands (`serve`, one-shot `example`).

<p align="right">(<a href="#readme-top">back to top</a>)</p>

### Features

* **Alice webhook** — accepts Dialogs requests, answers with plain text plus Yandex TTS markup; anonymous and new sessions get greeting or echo only, never the LLM.
* **LLM dialog** — OpenAI-compatible chat completions with a Russian persona prompt, per-turn deadline, and instant fallback on outage or empty completion.
* **TTS shaping** — markdown/SSML stripped, sentence count capped, Yandex pause markup injected; raw output never opens markup by accident.
* **Short-term dialog context** — bounded in-memory history (64 dialogs × 6 turns) keyed by user, not by application id.
* **Cross-session memory** — explicit facts and bounded turn history persisted in SQLite per user; facts are recalled into the persona prompt, and `запомни` / `забудь` add or clear them. Anonymous turns store nothing.
* **Smart-home control** — allowlisted users (`CHAT__ALLOWED_USER_IDS`) can switch Yandex Smart Home devices on/off or set brightness by voice; everyone else keeps chat, greeting and echo. Answers are deterministic post-action reports; failures degrade to a state-only summary with no actuation claim.
* **Observability** — Prometheus counters for LLM requests and fallbacks (`alice_llm_*`), memory recall hits (`alice_memory_hits_total`), IoT actions (`alice_iot_actions_total`) and IoT denials (`alice_iot_action_denied_total`), plus structured request logs.
* **SQLite out of the box** — no external database server; migrations run on startup via Goose.

### Built With

* [![Go][go-shield]][go-url]
* [![Fiber][fiber-shield]][fiber-url]
* [![Fx][fx-shield]][fx-url]
* [![CLI][cli-shield]][cli-url]
* [![Swagger][swagger-shield]][swagger-url]

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- GETTING STARTED -->
## Getting Started

Follow these steps to run the service locally.

### Prerequisites

* Go 1.26.7+
  ```sh
  go version
  ```
* `golangci-lint` v2.14.0 or later (optional but recommended)
  ```sh
  golangci-lint version
  ```
* `swag` CLI for docs generation
  ```sh
  go install github.com/swaggo/swag/cmd/swag@latest
  ```

### Installation

1. Clone the repo.
   ```sh
   git clone https://github.com/capcom6/alice-companion.git
   cd alice-companion
   ```
2. Download dependencies.
   ```sh
   make deps
   ```
3. (Optional) Generate OpenAPI docs.
   ```sh
   make gen
   ```
4. Build the binary.
   ```sh
   make build
   ```

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- USAGE EXAMPLES -->
## Usage

Run the server (default command):

```sh
go run .
```

Or with live reload:

```sh
make air
```

CLI commands:

```sh
go run . --help                     # list commands
go run . serve                      # explicit serve
go run . example                    # one-shot demo
go run . --version                  # print version
```

Default server address is `127.0.0.1:3000`.

Helpful endpoints:

* Health: `GET /health`, `/health/live`, `/health/ready`, `/health/startup`.
* Metrics: `GET /metrics`.
* OpenAPI docs: `http://127.0.0.1:3000/api/v1/docs`.
* Alice webhook: `POST /api/v1/alice/webhook?key=<secret>`.

Dialog behavior:

* New sessions and anonymous turns get a greeting or echo fallback — no LLM call.
* With an API key configured, authorized turns call the LLM under a per-turn wall-clock deadline; on any failure the service answers with the same instant fallback.
* Without an API key the service boots in fallback-only mode and never calls an LLM.
* Turns for one user are serialized, so a `забудь` cannot race a turn already in flight.
* Device control is fail-closed: only user IDs listed in `CHAT__ALLOWED_USER_IDS` reach the smart-home path, and only when `IOT__TOKEN` is set.

### Cross-session memory

Authorized turns (those with `session.user.user_id`) use SQLite memory; turns without a user id store nothing.

| Utterance        | Effect                                                                                                                |
| ---------------- | --------------------------------------------------------------------------------------------------------------------- |
| `запомни <fact>` | Stores one fact (case-insensitive trigger); answered with `Хорошо, запомню.` without calling the LLM.                 |
| `забудь`         | Deletes all facts and turns for the user and clears in-memory dialog; answered with `Хорошо, забыла.`                 |
| any other turn   | On a successful LLM answer, appends the user/reply pair to the bounded history, keeping the newest 24 turns per user. |

Facts are keyed by user id — never by session or application id. Up to 10 most recent facts are injected into the persona system prompt, so recall works across sessions and restarts. A first-turn `запомни ...` in a new session is stored instead of triggering the greeting. The short-term in-memory history remains capped at 6 turns per dialog.

Example:

```sh
curl -sS -X POST 'http://127.0.0.1:3000/api/v1/alice/webhook?key=<secret>' \
  -H 'Content-Type: application/json' \
  -d '{"session":{"message_id":11,"session_id":"s-11","user":{"user_id":"user-1"},"new":false},"request":{"command":"запомни меня зовут Аня","type":"SimpleUtterance"},"version":"1.0"}'
```

The ordered scenarios in [`requests.http`](requests.http) exercise remember, recall, forget, and the `alice_memory_hits_total` counter.

### Smart-home control

Authorized turns (those with `session.user.user_id`) for user IDs listed in `CHAT__ALLOWED_USER_IDS` can control Yandex Smart Home devices by voice, provided `IOT__TOKEN` is set. The device snapshot is fetched from the Yandex Smart Home user API (cached for 30 s) and injected into the user turn; the model then calls the single `control_device` tool. Everyone else keeps chat, greeting and echo — an empty allowlist disables device control for everyone.

| Voice request                     | Effect                                                                 |
| --------------------------------- | ---------------------------------------------------------------------- |
| «включи свет» / «выключи лампу»   | Switches the named device on or off; answered with a deterministic report («Готово: …»). |
| «установи яркость лампы на 50»   | Sets brightness (0–100) on the named device.                           |
| device request from anyone else   | Answered with «Извините, управление устройствами вам недоступно.» and counted in `alice_iot_action_denied_total`; no platform call is made. |
| device request while home is down | Answered with «Дом сейчас недоступен, попробуйте позже.»; a tool failure with nothing executed yet degrades to a state-only summary («Состояние дома: …») with no actuation claim. |

Only reversible on/off and brightness actions are in the v1 allowlist; each turn issues at most two platform calls inside the chat deadline. Device names resolve case-insensitively by id, name or alias from the snapshot. The Yandex token is sent only as a Bearer credential and is redacted from logs and errors.

```sh
IOT__TOKEN=y0_...                          # Yandex Smart Home OAuth token; empty disables IoT
CHAT__ALLOWED_USER_IDS='["user-1"]'        # session.user.user_id values allowed to control devices
```

Quality checks:

```sh
make fmt
make lint
make test
make coverage
```

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- CONFIGURATION -->
## Configuration

Configuration loads through `go-core-fx/config` with precedence: optional YAML file < `.env` < process environment. Copy [`.env.example`](.env.example) to `.env` — it is the full reference for every variable, its format, and its default.

The app boots with no environment variables set. These are required for the service to work as intended:

| Variable               | Purpose                                                                    |
| ---------------------- | -------------------------------------------------------------------------- |
| `ALICE__SHARED_SECRET` | Webhook secret; an empty value rejects every request with 401              |
| `LLM__API_KEY`         | Enables the LLM dialog; empty keeps the app in fallback-only greeting/echo |
| `IOT__TOKEN`           | Yandex Smart Home OAuth token; empty disables device control, chat keeps working |
| `CHAT__ALLOWED_USER_IDS` | User IDs allowed to control devices; empty disables device control for everyone (fail-closed) |

All other variables are optional and documented with defaults and examples in [`.env.example`](.env.example).

### Alice webhook URL

The Alice Dialogs webhook is `POST /api/v1/alice/webhook?key=<secret>`, where `<secret>` comes from `ALICE__SHARED_SECRET`. Put the full public HTTPS URL in the skill's **Webhook URL** field, for example `https://<public-host>/api/v1/alice/webhook?key=<secret>`; the default listener, `127.0.0.1:3000`, is not public, so forward HTTPS requests from a public host to it with a reverse proxy or tunnel. An empty secret or a missing or wrong `key` returns 401. Percent-encode the secret when building the URL (for example, `+` becomes `%2B`), or restrict it to unreserved characters; otherwise query parsing changes it and the request returns 401. Request logs record the path, not the full URL, so the key is not written to application logs. Still redact query strings in proxy and access logs.

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- ROADMAP -->
## Roadmap

- [x] Fiber API scaffold
- [x] OpenAPI + Swagger integration
- [x] Database module integration (SQLite via Bun + Goose migrations)
- [x] Alice webhook with shared-secret auth
- [x] LLM dialog with persona and fallback
- [x] Cross-session memory (SQLite facts and bounded turn history)
- [x] Smart-home control (allowlisted Yandex devices, deterministic reports)
- [ ] Auth middleware and RBAC
- [ ] CI release pipeline hardening

See the [open issues](https://github.com/capcom6/alice-companion/issues) for a full list of proposed features (and known issues).

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- CONTRIBUTING -->
## Contributing

Contributions are what make the open source community such an amazing place to learn, inspire, and create. Any contributions you make are **greatly appreciated**.

If you have a suggestion that would make this better, please fork the repo and create a pull request. You can also open an issue with the tag "enhancement".
Don't forget to give the project a star! Thanks again!

1. Fork the Project
2. Create your Feature Branch (`git checkout -b feature/AmazingFeature`)
3. Commit your Changes (`git commit -m 'Add some AmazingFeature'`)
4. Push to the Branch (`git push origin feature/AmazingFeature`)
5. Open a Pull Request

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- LICENSE -->
## License

Distributed under the Apache 2.0 License. See `LICENSE` for more information.

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- CONTACT -->
## Contact

Maintainer: [@capcom6](https://github.com/capcom6)

Project Link: [https://github.com/capcom6/alice-companion](https://github.com/capcom6/alice-companion)

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- ACKNOWLEDGMENTS -->
## Acknowledgments

* [Best README Template](https://github.com/othneildrew/Best-README-Template)
* [Go Fiber](https://github.com/gofiber/fiber)
* [Uber Fx](https://github.com/uber-go/fx)
* [Shields.io](https://shields.io)

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- MARKDOWN LINKS & IMAGES -->
[contributors-shield]: https://img.shields.io/github/contributors/capcom6/alice-companion.svg?style=for-the-badge
[contributors-url]: https://github.com/capcom6/alice-companion/graphs/contributors
[forks-shield]: https://img.shields.io/github/forks/capcom6/alice-companion.svg?style=for-the-badge
[forks-url]: https://github.com/capcom6/alice-companion/network/members
[stars-shield]: https://img.shields.io/github/stars/capcom6/alice-companion.svg?style=for-the-badge
[stars-url]: https://github.com/capcom6/alice-companion/stargazers
[issues-shield]: https://img.shields.io/github/issues/capcom6/alice-companion.svg?style=for-the-badge
[issues-url]: https://github.com/capcom6/alice-companion/issues
[license-shield]: https://img.shields.io/github/license/capcom6/alice-companion.svg?style=for-the-badge
[license-url]: https://github.com/capcom6/alice-companion/blob/master/LICENSE
[go-shield]: https://img.shields.io/badge/go-1.26%2B-00ADD8?style=for-the-badge&logo=go
[go-url]: https://go.dev/
[fiber-shield]: https://img.shields.io/badge/Fiber-v3-00b894?style=for-the-badge
[fiber-url]: https://github.com/gofiber/fiber
[fx-shield]: https://img.shields.io/badge/Uber%20Fx-DI-6f42c1?style=for-the-badge
[fx-url]: https://github.com/uber-go/fx
[cli-shield]: https://img.shields.io/badge/urfave%2Fcli-v3-00b4d8?style=for-the-badge
[cli-url]: https://github.com/urfave/cli
[swagger-shield]: https://img.shields.io/badge/OpenAPI-Swagger-85EA2D?style=for-the-badge
[swagger-url]: https://github.com/swaggo/swag
