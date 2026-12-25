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

## Releases

Each SDK has its own version, tag, and GitHub Release. The root `vX.Y.Z` tag releases the CLI only. SDK versions come from their manifests; Go derives its version from the tag.

| SDK | Tag | Version source |
|---|---|---|
| Go | `sdks/go/vX.Y.Z` | tag only (`go.mod` has no version field) |
| Python | `sdks/python/vX.Y.Z` | `sdks/python/pyproject.toml` |
| Rust | `sdks/rust/vX.Y.Z` | `sdks/rust/Cargo.toml` |
| TypeScript | `typescript-sdk-vX.Y.Z` | `sdks/typescript/package.json` |

Go requires the directory prefix: a module in a repository subdirectory must be tagged `<directory>/vX.Y.Z`. The root `v0.3.0` tag does not publish `github.com/ProjAnvil/coffer/sdks/go`. The TypeScript tag has no slash because it appears in the release download URL.

Install from GitHub:

```bash
go get github.com/ProjAnvil/coffer/sdks/go@v0.3.0
pip install "coffer-sdk @ git+https://github.com/ProjAnvil/Coffer.git@sdks/python/v0.3.0#subdirectory=sdks/python"
cargo add coffer-sdk --git https://github.com/ProjAnvil/Coffer.git --tag sdks/rust/v0.3.0
npm install https://github.com/ProjAnvil/Coffer/releases/download/typescript-sdk-v0.3.0/projanvil-coffer-0.3.0.tgz
```

pip needs `#subdirectory=` because the package is not at the repository root. Cargo scans the repository tree for the crate, so no path is needed. npm has no subdirectory syntax for git dependencies, so the TypeScript SDK ships as a packed `.tgz` release asset. `dist/` is gitignored, therefore the workflow runs `npm run build` before `npm pack`.

Release with `.github/workflows/release-sdk.yml`:

```bash
gh workflow run release-sdk.yml -f sdk=python -f version=0.3.0
```

The workflow checks the version against the manifest, creates an annotated tag, pushes it, and creates a GitHub Release. For TypeScript it also builds and uploads the tarball. Bump the manifest version first, then run the workflow. GitHub Packages is not used: it requires a classic PAT with `read:packages` even for public packages.

## Test

```bash
make sdk-test
```

Offline tests use an injected fetcher and ciphertext generated at test time.
Set `COFFER_SDK_E2E=1` plus `COFFER_TOKEN` to also run each SDK against the
real vault `ProjAnvil/coffer-vault`, profile `deepseek-v4`.
