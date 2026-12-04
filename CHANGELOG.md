# Changelog

All notable changes to alice-companion are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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
