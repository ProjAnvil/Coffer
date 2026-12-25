# Coffer - secrets in one Git repo, references in every project

**English** | [简体中文](README.zh-CN.md)

[![test](https://github.com/ProjAnvil/Coffer/actions/workflows/test.yml/badge.svg)](https://github.com/ProjAnvil/Coffer/actions/workflows/test.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Go 1.27.4](https://img.shields.io/badge/Go-1.27.4-blue.svg)](go.mod)

Coffer stores API keys as authenticated ciphertext in a single Git repository. A project keeps only a `coffer.yaml` reference. At startup the application fetches the ciphertext at a pinned commit or a branch, decrypts it with a local private key, and injects the values into memory.

No `.env` in the project. No plaintext in git history. Rotate a key once. Projects pinned to a commit opt in by updating the commit; projects on a branch pick it up on the next start.

## Highlights

- **One vault, many projects.** Profiles are global names. Multiple projects referencing `deepseek-v4` share the same values.
- **Post-quantum hybrid encryption.** age `mlkem768x25519` stanzas for the public-key layer, ChaCha20-Poly1305 for the symmetric layer. The vault repo can be public.
- **Commit-pinned or branch reads.** `coffer.yaml` pins a 40-hex commit SHA by default. Replace `commit` with `branch` when automatic following is preferred.
- **Binary-safe fetching.** The GitHub Contents API corrupts age payloads by UTF-8 re-encoding. SDKs use Contents to get the blob `sha`, then the Git Blobs API to get the original bytes.
- **Four language SDKs.** Go, TypeScript, Python, and Rust implement the same read contract. Nothing is written to disk.
- **One binary, two modes.** TUI on a terminal, line-mode CLI otherwise. Both call the same `internal/core`.

## Architecture

```
vault repo (single source of truth)
  ${profile}.meta                 plaintext JSON, template snapshot
  ${profile}.${field}.coffer     age ciphertext, one per field

local identity
  ~/.config/coffer/identity      private key, 0600, dir 0700
  ~/.config/coffer/recipient     public key
  ~/.config/coffer/config.yaml   repo, branch, user; no token

project
  coffer.yaml                    profile, repo, commit or branch; no values
```

```
coffer init -> keypair
coffer add  -> encrypt fields -> PUT /contents -> write .meta last
app start   -> read coffer.yaml -> Contents(sha) -> Blobs(bytes) -> age.Decrypt -> validate envelope -> memory
coffer set  -> rotate one field, version+1, old sha required
```

The writer side (`cmd/coffer`, `internal/core`, `internal/tui`) encrypts and uploads. The reader side (`sdks/`) fetches, decrypts, and validates. See [SPEC.md](SPEC.md) for the full contract.

## Install

Requires Go 1.27.4 or later.

```bash
go install github.com/ProjAnvil/coffer/cmd/coffer@v0.3.0
```

Or build from source:

```bash
git clone https://github.com/ProjAnvil/Coffer.git
cd Coffer
go build -o coffer ./cmd/coffer
```

SDKs are released independently. Each has its own tag and GitHub Release. Install directly from GitHub:

| Language | Install from GitHub |
|---|---|
| Go | `go get github.com/ProjAnvil/coffer/sdks/go@v0.3.0` |
| TypeScript | `npm install https://github.com/ProjAnvil/Coffer/releases/download/typescript-sdk-v0.3.0/projanvil-coffer-0.3.0.tgz` |
| Python | `pip install "coffer-sdk @ git+https://github.com/ProjAnvil/Coffer.git@sdks/python/v0.3.0#subdirectory=sdks/python"` |
| Rust | `cargo add coffer-sdk --git https://github.com/ProjAnvil/Coffer.git --tag sdks/rust/v0.3.0` |

Go requires the `sdks/go/vX.Y.Z` tag prefix for subdirectory modules. pip uses `#subdirectory=`. Cargo scans the repository tree for the crate. npm has no subdirectory syntax, so the TypeScript SDK ships as a `.tgz` release asset. The root `vX.Y.Z` tag releases the CLI.

Python and Rust need the reference `age` CLI v1.4.0+ as a decrypt helper. Go and TypeScript decrypt natively. See [sdks/README.md](sdks/README.md) for tag rules and the release workflow.

## Quick start

`COFFER_TOKEN` or `GITHUB_TOKEN` must hold a fine-grained PAT or GitHub App installation token with `Contents: read/write` on the vault repo only.

```bash
export COFFER_TOKEN=github_pat_...
coffer init --repo owner/coffer-vault
coffer add --template llm
```

`add` prompts for a profile and the four `llm` fields:

```
$ coffer add --template llm
profile: deepseek-v4
mode [openai|anthropic]: openai
baseUrl: https://api.deepseek.com/v1
api-key: ********
model: deepseek-v4
```

Write `coffer.yaml` in the project. Use `commit` for a pinned snapshot or `branch` to follow a branch head:

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
commit: 9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3a
```

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
branch: main
```

`commit` wins when both are present. Without either, `main` is used.

Verify without printing any value:

```bash
coffer verify --config coffer.yaml
```

Load in the application:

```go
import "github.com/ProjAnvil/coffer/sdks/go"

res, err := coffer.Load(coffer.Options{
    Profile: "deepseek-v4",
    Repo:    "ProjAnvil/coffer-vault",
    Commit:  "1dbce2be8a82460cfc48da7784b4039042214bca",
})
if err != nil { log.Fatal(err) }
key, _ := res.Get("api-key")
```

```ts
import { load } from "@projanvil/coffer"

const res = await load({
  profile: "deepseek-v4",
  repo: "ProjAnvil/coffer-vault",
  commit: "1dbce2be8a82460cfc48da7784b4039042214bca",
})
console.log(res.values["api-key"])
```

```python
from coffer import load

res = load(profile="deepseek-v4",
           repo="ProjAnvil/coffer-vault",
           commit="1dbce2be8a82460cfc48da7784b4039042214bca")
print(res.values["api-key"])
```

```rust
use coffer_sdk::{load, Options};

let opts = Options {
    profile: Some("deepseek-v4".into()),
    repo: Some("ProjAnvil/coffer-vault".into()),
    commit: Some("1dbce2be8a82460cfc48da7784b4039042214bca".into()),
    ..Default::default()
};
let res = load(&opts)?;
println!("{}", res.get("api-key").unwrap());
```

When the three options are omitted, `coffer.yaml` in the working directory is used. Identity comes from `$COFFER_IDENTITY` or `~/.config/coffer/identity`.

Rotate one field:

```bash
coffer set --profile deepseek-v4 --field api-key
```

`version` increments by 1. Projects pinned to the old commit SHA must update `commit` in `coffer.yaml` to see the new value. Projects using `branch` read the new value on the next start. `MinVersions` / `min_versions` rejects rollback to an older version in both modes.

## Shared vaults and per-user keys

An org can share one vault in two ways. Both keep personal keys out of a shared profile namespace.

**Personal branch.** Opt in at `init`:

```bash
coffer init --repo owner/coffer-vault --personal-branch --user alice
```

This creates `users/alice` from the repository default branch, writes `branch: users/alice` and `user: alice` into `~/.config/coffer/config.yaml`, and prints the `coffer.yaml` branch line to add to each project. Existing identities are kept; only the local config changes. GitHub branch protection on `users/*` controls who can push.

**Shared branch with `@USER`.** In a `.env` file resolved by an SDK `EnvExpander`:

```dotenv
OPENAI_API_KEY=${coffer:@USER.api-key}
```

`@USER` resolves from `COFFER_USER`, then `user` in `~/.config/coffer/config.yaml`, then the OS user name. The value is lowercased and normalized to `[a-z0-9-]`, so `Alice_Smith` becomes `alice-smith`. Undefined variables fail loud. `@USER` is flat, so dotenv tools expand no `${USER}` inside it. Foreign `${...}` forms pass through untouched.

Branches and `@USER` separate namespaces and write permissions. They do not encrypt one user's keys away from another. For cryptographic isolation, each profile is encrypted to a recipient keypair held by its owner.

## CLI

```
coffer                                      TUI main menu
coffer init                                 create Coffer keypair and local config
coffer add --template llm                   fill a profile, encrypt, upload
coffer set --profile P --field F             rotate one field value
coffer verify --config coffer.yaml           decrypt in memory; print field names and versions only
coffer list                                  list remote vault key files
coffer search <regex>                        search remote vault key files by name regex
coffer --no-tui ...                         force line-mode CLI
```

`list` and `search` read the vault branch and show `PROFILE`, `FIELD`, `KIND`, `SIZE`, and `NAME`. They need no identity and decrypt nothing.

On a terminal they open a pager. Left and right flip pages. Type to filter by key file name; Backspace deletes, Esc clears the filter, Ctrl+C quits. `--page-size N` sets rows per page (default 20), `--all` shows every row on one page. Off a terminal they print plain text, and `--page N` selects a page.

```bash
coffer list --page-size 10
coffer search '^deepseek-v4\.'
```

`coffer init` accepts `--repo`, `--branch`, `--user`, and `--personal-branch`. `$COFFER_USER` supplies the user name when `--user` is absent.

`--no-tui` or `COFFER_NO_TUI=1` forces line mode. Non-TTY stdin/stdout degrades to line mode automatically. `--repo owner/repo` or `$COFFER_REPO` supplies the vault address. In CI, `COFFER_API_KEY` supplies secret fields without a TTY.

## SDK matrix

| Directory | Runtime | Decryption |
|---|---|---|
| [sdks/go](sdks/go/README.md) | Go 1.27.4 | native `filippo.io/age` v1.4.0 |
| [sdks/typescript](sdks/typescript/README.md) | Node.js 20+, Bun, Deno; ESM only | native `age-encryption` 0.3.1 |
| [sdks/python](sdks/python/README.md) | Python 3.10+, zero dependencies | `age` CLI v1.4.0+ over stdin |
| [sdks/rust](sdks/rust/README.md) | Rust 2021 edition | `age` CLI v1.4.0+ over stdin |

Coffer writes `mlkem768x25519` stanzas. The Rust `age` crate 0.13.0 and `pyrage` 1.4.0 do not implement that stanza, so those two SDKs exec the reference CLI. The helper is a decryption dependency, not a security boundary. No secret is passed in argv.

All four SDKs validate the same invariants: a 40-hex commit SHA or a valid branch name, profile and repo fields, matching envelope `profile` and `field`, a field list from the pinned `.meta`, and `version` >= 1 and >= the optional per-field floor. `EnvExpander` supports `${coffer:<field>}`, `${coffer:<profile>.<field>}`, and `@USER` in the key. Any error fails loud.

## Security model

Coffer blocks source code, `.env`, git history, shell history, command-line arguments, logs, and disk caches. Plaintext exists only in application process memory.

Coffer does not block another process of the same OS user on the same machine. Attaching can read process memory. Run AI coding agents under a separate OS user or container, do not share the PID namespace, env, or volumes, and make the private key directory readable only by the coffer user. The private key can decrypt every profile, so treat it as the single point of compromise.

age authenticates ciphertext but does not authenticate the uploader. Anyone who can push can replace ciphertext or roll back to a valid older commit. Pin the commit SHA, enforce the monotonic `version` check, and add Sigstore or minisign signatures if needed. Branch mode follows a mutable ref; it gives up the immutable pin and relies on branch protection plus version floors. A public repo also leaks profile and field names and archives ciphertext permanently, so rotate every key value after a master key change.

Full analysis: [SPEC.md](SPEC.md), section 10.

## Development

```bash
make build        # go build ./...
make test         # go test -race ./...
make cover-check  # enforce minimum statement coverage
make sdk-test     # offline tests for all four SDKs
make sdk-e2e      # also run real-vault SDK tests
make e2e          # CLI against a real private vault
```

End-to-end setup: [e2e/README.md](e2e/README.md). SDK contract and tests: [sdks/README.md](sdks/README.md).

## Documentation

- [SPEC.md](SPEC.md) - design spec, file formats, CLI and SDK contract, security boundary, cryptographic rationale.
- [CHANGELOG.md](CHANGELOG.md) - release notes.
- [README.zh-CN.md](README.zh-CN.md) - Simplified Chinese translation of this README. English is the canonical version.

## Versioning

This project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Versions below 1.0.0 are in initial development; the public API may change. Release notes follow [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## License

[MIT](LICENSE) Copyright (c) 2026 ProjAnvil
