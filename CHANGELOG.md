# Changelog

All notable changes to alice-companion are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### New Features

#### Smart-Home Control

- **Voice device control** — allowlisted users (`CHAT__ALLOWED_USER_IDS`, JSON array of `session.user.user_id` values) can switch Yandex Smart Home devices on/off or set their brightness by voice via the single `control_device` tool; device names resolve case-insensitively by id, name or alias from the platform snapshot
  ```bash
  IOT__TOKEN=y0_...                          # Yandex Smart Home OAuth token; empty disables IoT
  IOT__TIMEOUT=750ms                         # per-call timeout (default)
  CHAT__ALLOWED_USER_IDS='["user-1"]'        # empty fails closed — device control off for everyone
  ```
- **Deterministic post-action reports** — tool turns are answered with a local report («Готово: …» / «Не удалось: …») built from the platform result, never a second model completion; at most two platform calls per turn inside the chat deadline
- **Fail-closed denies** — anonymous turns and users outside the allowlist are refused before any tool work («Извините, управление устройствами вам недоступно.») and counted in `alice_iot_action_denied_total`; an unavailable home answers («Дом сейчас недоступен, попробуйте позже.») and a tool failure with nothing executed yet degrades to a state-only summary («Состояние дома: …») with no actuation claim
- **Snapshot context** — for allowlisted turns the device snapshot (30 s cache) is injected into the user-turn tail so the system prompt and tool prefix stay byte-stable and cacheable

#### Observability

- **IoT metrics** — Prometheus counters for device actions (`alice_iot_actions_total`) and IoT denials (`alice_iot_action_denied_total`)

## [0.2.0] - 2026-12-21

### New Features

#### Cross-Session Memory

- **Per-user memory** — explicit facts are stored in SQLite keyed by `session.user.user_id` and recalled into the persona prompt (up to 10 most recent facts) across sessions and restarts; bounded turn history (newest 24 turns per user) is persisted alongside
  ```
  запомни меня зовут Аня   → Хорошо, запомню.   (stored without an LLM call)
  забудь                    → Хорошо, забыла.    (clears facts, turns and in-memory dialog)
  ```
- **Anonymous turns store nothing** — turns without a user id never write memory rows

#### Observability

- **Memory metrics** — Prometheus counter for recall hits (`alice_memory_hits_total`)

## [0.1.0] - 2026-12-17

### New Features

#### LLM Dialog

- **LLM-backed dialog** — authorized webhook turns now call an OpenAI-compatible chat completions API under a per-request wall-clock deadline (`CHAT__DEADLINE`, default `2800ms`); replies are capped to three short sentences
  ```bash
  LLM__API_KEY=sk-...        # enables the LLM; empty keeps fallback-only mode
  LLM__MODEL=gpt-4o-mini     # default model
  LLM__BASE_URL=             # optional custom OpenAI-compatible endpoint
  ```
- **Persona prompt** — default Russian persona built around `CHAT__NAME` (default `Алиса`), or a full system prompt via `CHAT__PROMPT`
- **Instant fallback** — new sessions and anonymous turns get a greeting or echo without an LLM call; any LLM failure, timeout, or empty completion answers with the same fallback so the skill never stalls
- **Dialog memory** — bounded in-memory history (64 dialogs × 6 turns) keyed by the privileged user id, so multi-turn context survives within a session

#### Voice Output

- **Yandex TTS shaping** — answers are stripped of markdown and generic SSML, capped in length, and rendered with Yandex-specific stress and pause markup; the plain-text reply and the `tts` field always agree
- **Safe echo** — the echoed user phrase never carries characters that would open TTS markup

#### Observability

- **LLM metrics** — Prometheus counters for LLM requests and fallbacks (`alice_llm_*`)

## [0.0.1] - 2026-12-04

### New Features

#### Alice Webhook

- **Alice Dialogs endpoint** — `POST /api/v1/alice/webhook?key=<secret>` accepts a Dialogs request and answers with plain text plus TTS markup; the shared secret comes from `ALICE__SHARED_SECRET`, and an empty secret or wrong `key` returns 401

#### Storage

- **SQLite persistence** — pure-Go `modernc.org/sqlite` driver, no external database server; Goose migrations apply automatically on startup (`DATABASE__URL`, default `sqlite://data/alice-companion.db`)

#### Platform

- **Fiber HTTP server** with Uber Fx modular DI, default listen address `127.0.0.1:3000`
- **OpenAPI docs** at `/api/v1/docs` and health endpoints at `/health`, `/health/live`, `/health/ready`, `/health/startup`
- **CLI** — `serve` (default), one-shot `example`, and `--version`
- **Configuration** via `.env` and optional `CONFIG_PATH` YAML (YAML < `.env` < process env)
