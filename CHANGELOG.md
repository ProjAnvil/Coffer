# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-21

First public release. Initial development version: the public API may change before 1.0.0.

### Added

- `coffer` CLI and TUI for writing secrets to a Git vault: `init`, `add`, `set`, and `verify`.
- PQ hybrid encryption with age `mlkem768x25519` recipients and ChaCha20-Poly1305 content encryption.
- GitHub Contents API backend for encrypted writes, with `sha`-guarded updates and a plaintext `.meta` completion marker.
- Built-in `llm` template with fields `mode`, `baseUrl`, `api-key`, and `model`, plus field and profile name validation.
- In-memory loader with envelope validation: `profile`, `field`, and monotonic `version`.
- Binary-safe ciphertext reads via Contents blob `sha` followed by the Git Blobs API.
- Project config `coffer.yaml` with a pinned 40-hex commit SHA, and per-field version floors to reject rollback.
- SDKs for Go, TypeScript, Python, and Rust, each with offline unit tests and real-vault integration tests.
- End-to-end harness covering `init`, `add`, duplicate rejection, ciphertext inspection, `verify`, in-memory load, `set` rotation, commit-pin isolation, and rollback rejection.
- CI workflow for Go build, vet, coverage, and SDK tests, plus Makefile targets for coverage and SDK testing.
- English design spec, bilingual README with English as the canonical version, and MIT license.

### Security

- Private key is stored at `~/.config/coffer/identity` with mode 0600 in a 0700 directory.
- Tokens are read from `COFFER_TOKEN` or `GITHUB_TOKEN` and are never written to disk.
- Secret fields use hidden terminal input; no echo, no shell history, no logs.
- Legacy X25519-only recipients are rejected; only PQ hybrid keys are written.
- `coffer verify` decrypts in memory and prints only field names and versions.

[Unreleased]: https://github.com/ProjAnvil/Coffer/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/ProjAnvil/Coffer/releases/tag/v0.1.0
