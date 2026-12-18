# Coffer SDKs

One directory per language. Each SDK implements the same contract from
`SPEC.md` section 9: read a project `coffer.yaml`, fetch ciphertext from a
pinned commit, decrypt in memory, validate the envelope, return values to the
caller. Nothing is written to disk.

```
sdks/go/           Go, native PQ hybrid decryption (filippo.io/age)
sdks/typescript/   TypeScript, native PQ hybrid decryption (age-encryption)
sdks/python/       Python, age CLI v1.4.0+ as decrypt helper
sdks/rust/         Rust, age CLI v1.4.0+ as decrypt helper
```

## Why two SDKs use the `age` CLI

Coffer writes `mlkem768x25519` age stanzas (ML-KEM-768 + X25519 HPKE).
Go `filippo.io/age` v1.4.0 and npm `age-encryption` 0.3.1 implement it
natively. The Rust `age` crate 0.13.0 and `pyrage` 1.4.0 do not; pyrage
supports a different `mlkem768p256tag` stanza. Those two SDKs therefore exec
the reference `age` CLI v1.4.0+ over a stdin pipe. Spec 8.6 already allows
this for languages without a native implementation.

The CLI helper is a decryption dependency, not a security boundary. Plaintext
still enters the SDK process memory, as it must. No secret is passed in argv.

Build the helper:

```bash
GOBIN=$(pwd)/sdks/testdata/bin go install filippo.io/age/cmd/age@v1.4.0
GOBIN=$(pwd)/sdks/testdata/bin go install filippo.io/age/cmd/age-keygen@v1.4.0
```

Set `COFFER_AGE_BIN` to that directory if it is not on `PATH`.

## Contract

Identity lookup order: `$COFFER_IDENTITY` (content or path), then
`$HOME/.config/coffer/identity`. Multiple lines support key rotation.

Token: `$COFFER_TOKEN` or `$GITHUB_TOKEN`. Required for private vaults.

Fetch is binary-safe and two-step. `GET /repos/O/R/contents/{path}?ref={commit}`
returns the blob `sha`; `GET /repos/O/R/git/blobs/{sha}` returns base64 raw
bytes. The Contents API `content` field re-encodes binary as UTF-8 and corrupts
age payloads. See `SPEC.md` section 9.

Validation: `coffer.yaml` commit must be 40 hex chars; meta template must be
`llm` v1 with exactly `mode`, `baseUrl`, `api-key`, `model`; each envelope's
`profile` and `field` must match its path; `version` must be >= 1 and >= the
optional per-field floor. Fail loud on any error.

## Test

```bash
make sdk-test
```

Offline tests use an injected fetcher and ciphertext generated at test time.
Set `COFFER_SDK_E2E=1` plus `COFFER_TOKEN` to also run each SDK against the
real vault `ProjAnvil/coffer-vault`, profile `deepseek-v4`.
