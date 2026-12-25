# Coffer Spec

## 1. Purpose and Problem

Problem: one `.env` per project. Adding a project means copy-pasting api keys. Rotating a key means editing N directories. Plaintext ends up in N files, N git histories, N machines.

Coffer puts keys in one Git repository. Projects keep a reference, not a value. At startup the application fetches ciphertext by reference, decrypts it with a local private key, and injects the values into memory.

Three invariants:

- No key values in the project directory. No `.env`, no plaintext copies.
- The repository is the single source of truth. Change one place, and every project picks up the new value on its next start.
- Each machine holds one private key. That key is the only local object that needs protection.

The core capability is the template. The user selects a template, fills the prompted fields, and ciphertext is written to the repository. Typical case: record "my deepseek v4 key". The user runs `coffer add --template llm`, fills mode, baseUrl, api-key, model, picks a profile name, and gets 5 files. Application startup only needs `coffer.Load(profile)`.

The repository can be public. Ciphertext is authenticated encryption; Git is only storage for encrypted blobs.

## 2. Terms

- profile: global name for a group of values, e.g. `deepseek-v4`. Reuse across projects relies on it.
- template: definition of a field list. Built in: `llm`.
- field: one entry in a template, corresponding to one kv file.
- meta: plaintext metadata file recording the template snapshot used by that profile.
- vault repo: single source of truth, stores all meta and kv files.
- reference: profile name plus a commit SHA or branch name in the project config, without values.
- user: normalized Coffer identity name used for `@USER` expressions and `users/<user>` branches.
- writer side: CLI and TUI modes of the same binary; writes the repository.
- reader side: SDKs for each language; reads the repository.

## 3. Central Management

Three layers:

- vault repo: single source of truth. Stores `${profile}.meta` and `${profile}.${field}.coffer`.
- local identity: `~/.config/coffer/identity`. The only local secret.
- project config: `coffer.yaml` in the project. Contains references only, no values.

Project-side config:

```yaml
profile: deepseek-v4
repo: owner/coffer-vault
commit: 9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3a
```

`commit` is optional. If absent, `branch` selects the ref; if both are absent, `main` is used. `commit` wins when both are present. A commit pin is immutable and does not follow a branch. A branch read follows the branch head and relies on branch protection plus `MinVersion` floors for rollback resistance. `profile` is a global name. Multiple projects referencing the same profile reuse the same group of keys. Different projects can reference different profiles.

Data flow:

```
coffer add (once) -> vault repo
app start -> read coffer.yaml -> fetch .meta + .coffer -> age.Decrypt -> config struct
```

There is no `.env`, no key copy, and no git plaintext in the project. An AI coding agent reading source, reading `.env`, or reading git history cannot obtain the values.

**Rotation**. Run:

```
coffer set --profile deepseek-v4 --field api-key
```

Flow: read the remote `sha` of that file, PUT with the `sha` to overwrite the single `.coffer`, and increment the envelope `version` by 1. Other kv files and meta are untouched. Every project referencing that profile picks up the new value on its next start. No need to enter any project directory, no copy-paste. This is the direct benefit of a single central place.

**Adding a project**. Write one `coffer.yaml` and fill in the profile name. No keys, no copying files.

## 4. Repository Layout

After applying one template, the repository gains 5 files, all flat at the repository root:

```
${profile}.meta
${profile}.mode.coffer
${profile}.baseUrl.coffer
${profile}.api-key.coffer
${profile}.model.coffer
```

`.meta` is plaintext, committable and readable. The 4 `.coffer` files are age ciphertext, each with its own independent random file key. Fields `mode` and `baseUrl` are not secrets, but are still encrypted to keep the "encrypt everything" consistency.

`.coffer` is a Coffer file marker, decoupled from the encryption implementation. age is the encryption format and the Go library `filippo.io/age`; the spec is at `age-encryption.org/v1`. Decryption identifies the format from the header stanza in the file header, not from the extension. Changing the encryption algorithm does not require changing the suffix.

Naming rules:

```
profile  : ^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$
field    : ^[A-Za-z][A-Za-z0-9-]*$   (from the template allowlist; no arbitrary input)
```

Both forbid `/`, `\`, `..`, a leading dot, and the empty string. The path is built as `profile + "." + field + ".coffer"`. Validation must pass before concatenation, otherwise path traversal could overwrite any file in the repository.

## 5. Template Definition

Built-in template `llm`, version 1:

| field id | prompt | type | validation |
|---|---|---|---|
| `mode` | mode | enum | `openai` or `anthropic` |
| `baseUrl` | baseUrl | string | valid http/https URL, no query, no fragment |
| `api-key` | api-key | secret | non-empty, length 8..512, no echo on input |
| `model` | model | string | non-empty, length 1..128 |

`mode` decides how the reader side maps values onto target variables such as `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL`. The mapping table is implemented by the SDKs and is not written into the repository.

The template registry is a compile-time built-in `map[string]Template`. Adding a template requires a release. It is never loaded dynamically from the repository, to prevent repository content from controlling CLI behavior.

## 6. meta Format

`${profile}.meta` is plaintext JSON:

```json
{
  "schema_version": 1,
  "profile": "deepseek-v4",
  "template": {
    "id": "llm",
    "version": 1,
    "fields": ["mode", "baseUrl", "api-key", "model"]
  },
  "created_at": "2026-12-17T23:14:00Z",
  "version": 1
}
```

`schema_version` governs evolution of the meta format itself. `template.version` governs evolution of the field list. `fields` is a snapshot: the reader side uses it to know which kv files to read, without guessing file names. Future extensions (labels, notes, rotation policy, recipient list) go into new top-level fields; they do not change the semantics of existing fields.

meta contains no field values, no private key, and no recipient public key.

## 7. kv File Format

The plaintext of each `.coffer` after decryption is a JSON envelope:

```json
{
  "profile": "deepseek-v4",
  "field": "api-key",
  "value": "sk-...",
  "version": 1,
  "updated_at": "2026-12-17T23:14:00Z"
}
```

The reader side verifies that `profile` and `field` both match the requested path. This prevents a ciphertext file from being copied under a different profile. `version` is monotonic and, together with commit SHA pinning, prevents rollback.

## 8. Writer Side: CLI and TUI

### 8.1 Commands and Modes

`coffer` is the binary name. The same binary provides both a TUI and a line-mode CLI:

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

Mode selection: `--no-tui` or `COFFER_NO_TUI=1` forces line mode; non-TTY stdin/stdout automatically degrades to line mode; otherwise the TUI starts. `coffer init`, `add --template llm`, and `set` enter the corresponding initial state directly under the TUI, with command-line arguments only skipping the menu. Both modes call the same `internal/core`; behavior and write order are identical.

`init` is idempotent. If an identity already exists, it is not overwritten and the command returns success. `init` requires a vault address: `--repo owner/repo`, `$COFFER_REPO`, or a prompt in line mode. The address is validated by `ValidateRepo` before being written to config.

End-to-end flow: `init` generates a keypair. `add` encrypts plaintext with the public key and uploads ciphertext to the GitHub repo. At application startup the SDK downloads the ciphertext, decrypts it with the local private key, and injects it into memory.

"Encrypt plaintext with the public key" is interface semantics. Internally age uses a hybrid scheme: it generates a random file key, wraps that file key with the recipient public key, and encrypts the content with ChaCha20-Poly1305. Plaintext never enters public-key operations. RSA encrypting plaintext directly has a length limit and no authentication, so it is not used.

### 8.2 init Flow

1. Create `~/.config/coffer/` with mode 0700.
2. Generate a Coffer-specific keypair. Use the PQ hybrid recipient from age v1.3.0+, or `age-plugin-pq`. The private key comes from the system CSPRNG; user-supplied passphrase-derived keys are not accepted. Legacy non-PQ X25519-only keys are forbidden; v1.4.0 warns about them and a future version will refuse to encrypt to them.
3. Write the private key to `~/.config/coffer/identity` with mode 0600. Write the public key to `~/.config/coffer/recipient` with mode 0644.
4. Write `~/.config/coffer/config.yaml` containing `repo`, `branch`, and optional `user`. The token is read from `$GITHUB_TOKEN` or `$COFFER_TOKEN` and is never written to disk.
5. Print the recipient fingerprint and ask the user to confirm.

**Personal branch option.** `coffer init --personal-branch [--user NAME]` derives `user` from `--user`, `$COFFER_USER`, or the OS user name, then normalizes it to `profileRe`: lowercase, non-alphanumeric runs collapsed to `-`, leading and trailing separators rejected. It sets `branch` to `users/<user>`, creates that branch from the default branch head via `GET /git/ref/heads/{default}` then `POST /git/refs`, and stores `branch` and `user` in local config. An existing identity is never overwritten; only config is updated. GitHub branch protection on `users/*` enforces write ownership.

The private key does not enter the repository, container images, or the project working directory.

### 8.3 add Flow

```
$ coffer add --template llm
profile: deepseek-v4
mode [openai|anthropic]: openai
baseUrl: https://api.deepseek.com/v1
api-key: ********
model: deepseek-v4
```

Interaction order: fill the profile first, then fill the four parts in template field order. Fields of type `secret` use hidden terminal input: no shell history, no echo, no logs.

Existence is checked immediately after the profile is entered, before collecting the remaining fields, so the user does not discover a conflict only after typing everything. Two checks:

- Remote: `GET /repos/{owner}/{repo}/contents/${profile}.meta?ref={branch}`. 200 means it exists and is rejected; 404 means it is free.
- Local: check whether a draft meta of the same name already exists in the working directory, and reject if so.

On rejection, report the error and exit without overwriting. The user can rerun with a different profile name. The repository is shared, so a local-only check is insufficient.

Write order: check for duplicates, encrypt the 4 kv files and `PUT /repos/{owner}/{repo}/contents/{path}` in sequence, then write `${profile}.meta` last. meta is the completion marker, so a mid-run failure cannot produce the valid-looking illusion of "meta present but kv missing". The PUT body carries `message`, `content` (base64), and `branch`; updating an existing file must carry the old `sha`, which adds a second layer of protection against concurrent writes on the GitHub side.

Failure handling: any failed step exits immediately; already-written kv files are not rolled back automatically. Orphan kv files are overwritten by the next `add` for the same profile, where the PUT must carry that file's `sha`. Decryption failure, network failure, and version rollback all fail loud; there is no fallback to plaintext and no plaintext cached to disk.

### 8.4 set Flow

Rotates a single field. Difference from `add`: the profile must already exist and meta must exist.

1. Validate the profile and field names. The field must be in meta's `template.fields`.
2. Read the remote target file's current `sha` and envelope `version`.
3. Collect the new value. Secret fields use hidden input.
4. Encrypt to produce new ciphertext, with `version` = old value + 1 and `updated_at` = current time.
5. PUT with the old `sha` to overwrite. Other files and meta are untouched.

The monotonic `version` check is enforced on the reader side. A project pinned to a commit SHA must update `commit` in `coffer.yaml` to see the new value. This is an explicit action, not automatic following. A project reading `branch` sees the new value on its next start.

### 8.5 Token Permissions

Use a fine-grained PAT or a GitHub App installation token with `Contents: read/write` on that repo only. Do not use the classic `repo` scope.

### 8.6 TUI

Uses `github.com/charmbracelet/bubbletea` with `bubbles` and `lipgloss`. Versions are pinned in `go.mod`, not `latest`.

Directory split:

```
cmd/coffer/main.go       mode selection and startup
internal/core/           no UI dependency: init, add, set, encryption, duplicate check, upload
internal/tui/            Model, Init, Update, View
```

`internal/core` does not import bubbletea. CLI and TUI only handle input and output; business logic is not duplicated.

**Architecture**. Elm model: `Model`, `Init() tea.Cmd`, `Update(tea.Msg) (tea.Model, tea.Cmd)`, `View() string`. State machine:

```
menu -> init -> done
menu -> add -> template -> profile -> fields[0..n-1] -> confirm -> uploading -> done
menu -> set -> profile -> field -> value -> confirm -> uploading -> done
```

Msg types: `checkProfileMsg{exists bool, err error}`, `uploadProgressMsg{done, total int}`, `uploadResultMsg{err error}`. Remote API calls go into a `tea.Cmd`, executed by a goroutine that returns a Msg. Update performs no blocking IO, so the UI does not freeze. The upload Cmd issues serial PUTs in the order of 8.3 and returns a progress Msg for each one.

**Components**. Menu and template selection use `bubbles/list`; field input uses `bubbles/textinput`; duplicate-check waiting and upload progress use `bubbles/spinner` with a custom progress bar; key hints use `bubbles/help`; styling uses `lipgloss`. Startup uses `tea.WithAltScreen()`.

**Profile duplicate check** corresponds to 8.3: pressing Enter on the profile field issues the `checkProfile` Cmd and a spinner waits. On conflict, report the error inline in the form, stay on the profile step, do not enter the field step, and do not allow overwriting.

**Secret input**. This is the main TUI risk.

- `api-key` uses `textinput.EchoNone`. Do not use `EchoPassword`: the number of mask characters leaks the length.
- `Model` must hold the plaintext to encrypt it, but `View()` must not render it. The confirmation page shows only the field name plus `[set]`, with no value and no length. Error messages, the status bar, and help text must not contain the value either.
- Secrets are carried as `[]byte` in the core layer, not `string`. A Go string is immutable and cannot be erased; use `clear(buf)` when done. Wipe on every path: exit, cancel, Ctrl+C, and completion.
- Disable `tea.LogToFile`. It writes debug logs to a file, and Msg content may land on disk. Production builds do not call it.
- Use the alt screen so masks and forms do not remain in terminal scrollback. bubbletea restores the original screen on exit.
- Do not write input history files, do not cache completions, and do not print plaintext to stderr.

**Secrets in line mode**. The line-mode CLI reads the secret from stdin with terminal echo disabled. It is not read from a flag, because flags enter `ps` and shell history. CI can pass the `COFFER_API_KEY` environment variable, which does not touch disk. With no TTY and no environment variable, it reports an error immediately instead of waiting silently.

### 8.7 list and search

`coffer list` lists the vault root at the configured branch through `GET /repos/{owner}/{repo}/contents/?ref={branch}`. `coffer search <regex>` filters the same listing with a Go RE2 regular expression on the file name. Neither command decrypts anything, reads the identity, or prints values.

Each row shows `PROFILE`, `FIELD`, `KIND`, `SIZE`, and `NAME`. The name parser accepts `${profile}.meta` as kind `meta` and `${profile}.${field}.coffer` as kind `kv`, after profile and field validation. Any other file is kind `other`.

Rows sort by name. On a TTY, `list` and `search` open the interactive pager in `internal/tui/pager.go`. Left and right flip pages. Typing filters rows by a case-insensitive substring of `Name`; Backspace deletes the last filter character, Esc and Ctrl+U clear the filter, and Ctrl+C quits. The filter restarts on page 1. A short terminal caps rows per page to the visible height minus the header and footer.

`--page-size N` sets rows per page (default 20), and `--all` disables paging. Off a TTY the commands print plain text; `--page N` (1-based, default 1) selects a page there. Out-of-range pages and invalid regular expressions fail loud.

## 9. Reader Side Contract

SDK default private key lookup order: `$COFFER_IDENTITY` (content or path) -> `~/.config/coffer/identity` -> OS Keychain / `age-plugin-se` / `age-plugin-yubikey`. Use `age.ParseIdentities` to read a multi-line identity file, which supports old and new private keys coexisting during rotation.

`Load(profile)` reads `coffer.yaml`, then `${profile}.meta`, then fetches the `.coffer` files listed in `template.fields`. Each ciphertext goes through `age.Decrypt`, after which the envelope's `profile`, `field`, and `version` are validated. Values are written directly into an in-process config struct or `os.Setenv`, never to disk.

**Ciphertext reads must be binary-safe.** age ciphertext contains a ChaCha20-Poly1305 binary payload and is not valid UTF-8. The GitHub Contents API `content` field re-encodes it as UTF-8, rewriting the binary payload while `sha` and `size` still show the original values: silent ciphertext corruption. `Accept: application/vnd.github.raw` takes the same path and corrupts it too. Writes via `PUT /contents` base64 are binary-safe; the problem exists only on reads.

Correct read: first `GET /repos/{owner}/{repo}/contents/{path}?ref={commitSHA}` to get the blob `sha`, then `GET /repos/{owner}/{repo}/git/blobs/{sha}` to get the base64 original bytes. The Git Blobs API performs no UTF-8 re-encoding. Two requests buy correctness. A public repo could use `raw.githubusercontent.com/{owner}/{repo}/{commitSHA}/{path}` to save API quota; a private repo cannot. All SDKs implement the uniform "Contents for sha -> Blobs for bytes" path to avoid forking on repository visibility.

`coffer verify` is the line-mode entry point for this read path: it loads the profile, decrypts in memory, and prints only field names and versions, never values.

SDKs live under `sdks/` in this project, one directory per language:

```
sdks/go/          native PQ hybrid, filippo.io/age v1.4.0
sdks/typescript/  native PQ hybrid, age-encryption 0.3.1
sdks/python/      age CLI v1.4.0+ as decrypt helper
sdks/rust/        age CLI v1.4.0+ as decrypt helper
```

Language coverage is limited by age implementations. Coffer writes the `mlkem768x25519` stanza. Go's `filippo.io/age` v1.4.0 and npm `age-encryption` 0.3.1 support it natively. The Rust `age` crate 0.13.0 does not; `pyrage` 1.4.0 supports a different `mlkem768p256tag` stanza. The Python and Rust SDKs therefore exec the reference `age` CLI v1.4.0+ over a stdin pipe. C#/.NET, PHP, and Ruby have no mature implementation either and can only exec the `age` CLI or use `rage-wasm`.

The CLI helper is a decryption dependency, not a security boundary. Plaintext still enters the SDK process memory, as it must on the reader side. No secret is passed in argv.

All four SDKs implement the same four steps: `loadIdentity`, `fetch`, `age.Decrypt`, envelope validation. All four have offline unit tests and real-vault integration tests. Run `make sdk-test` and `make sdk-e2e`.

### 9.1 Expression variables

`EnvExpander` resolves `${coffer:<key>}` in `.env` values. The key grammar is flat: `<field>` or `<profile>.<field>`, with an optional `@USER` variable token. Nested `${...}` forms are not supported.

```
${coffer:@USER.api-key}          -> profile "alice", field "api-key"
${coffer:deepseek-@USER.api-key} -> profile "deepseek-alice", field "api-key"
```

`@USER` resolves from `COFFER_USER`, then `user` in `~/.config/coffer/config.yaml`, then the OS user name. Whitespace-only values fall through. Normalization follows `profileRe` and rejects non-ASCII input so distinct OS users cannot silently collapse to the same profile prefix. An unknown `@VAR` or unresolved `@USER` fails loud; no empty-string fallback. After expansion, the profile and field must match `profileRe` and `fieldRe`. Foreign `${...}` forms pass through untouched. Dotenv tools do not expand `@USER`, so expansion order with external tools is deterministic.

Branches and `@USER` partition namespaces and write permissions. They do not provide cryptographic isolation: any org member with repo read access can read all ciphertext, and a profile encrypted to another user's recipient cannot be decrypted or rotated. Cryptographic isolation requires encrypting each profile to its recipient set.

## 10. Security Boundary and Deployment Assumptions

Coffer blocks source code, `.env`, git history, shell history, command-line arguments, logs, and disk caches. Plaintext exists only in the application process memory.

Coffer does not block other processes of the same OS user on the same machine. Attaching can read process memory. In 2019 ISE used memory forensics to extract master keys from 1Password 7, 1Password 4, Dashlane, KeePass, and LastPass in the locked state. Vendors responded that there is no effective defense once the local machine is compromised. An AI coding agent often persists on the same machine under the same user and can keep waiting for the unlocked state. Therefore "the local machine is trusted" is not an assumption of Coffer.

Deployment assumptions:

- Put the AI coding agent under a separate OS user or container. Do not share the PID namespace, env, or mounted volumes. Make the private key directory readable only by the coffer user. Cross-user attach requires admin or root.
- Sign the Coffer binary with the Hardened Runtime: `codesign --options runtime`, with SIP enabled. `task_for_pid` is denied for hardened processes.
- The private key can live in a Secure Enclave or YubiKey via `age-plugin-se` / `age-plugin-yubikey`. Hardware protects only the master private key; plaintext remains in process memory after decryption.

In-process mitigations reduce residue but do not block attach: `clear()` a `[]byte` when done, no `string` intermediate, `PR_SET_DUMPABLE=0` or `MADV_DONTDUMP` to exclude core dumps, `unix.Mlock` to prevent paging, and no `tea.LogToFile`. The Go GC does not erase the heap, and the number of copies is not controllable. The TUI carries plaintext into `Model` and `tea.Msg`, adding one more layer of memory residency compared to the line-mode CLI. Rust's `zeroize` and `secrecy` erase residue only after Drop and do not block reading the current value; changing language does not change this boundary.

Optional deployment mode `coffer serve`: a daemon runs as a separate user, holds the private key, and handles decryption and injection. Applications reach it over a loopback socket or `HTTPS_PROXY` and receive only dummy values. Direct SDK reads become handle requests. This mode is mutually exclusive with the direct SDK reads in section 9; choose one. It moves plaintext out of the process the agent can read, at the cost of one more resident service.

Not done: do not outsource encryption to system commands. `Cmd.Args` enters `ps`, the `Cmd.Stdin` buffer stays on the Go heap, and the child process memory can also be attached. Plaintext only moves to another process; it does not disappear.

The private key can currently decrypt every field of every profile, so it is a single point of compromise. The directory is 0700 and the file 0600; an AI coding agent on the same machine under the same user can read it directly, which is equivalent to obtaining all api keys.

age provides authentication, so tampering with ciphertext causes decryption to fail. But age does not guarantee "who uploaded it": anyone who can push can replace ciphertext to cause DoS or roll back to a valid ciphertext from an older commit. Pin the commit SHA, enforce the monotonic `version` check, and if necessary add Sigstore or minisign signatures with the public key pinned on the application side. Branch mode follows a mutable ref and gives up the immutable pin; use branch protection and version floors there.

A public repo exposes all profile names and field names, which is metadata leakage and generally acceptable. It also means ciphertext is archived by anyone indefinitely: rotating the master key requires re-encrypting every file, and old ciphertext stays in git history forever. Therefore every api key value inside must be rotated after a master key change. The same applies to revocation: re-encrypt all files to the remaining recipients and rotate the values.

## 11. Cryptographic Selection Rationale

The November 2026 "LLM broke RSA-2048" rumor does not hold up. On November 25 Scott Aaronson blogged that a lab held a cryptographic result, without naming an algorithm. On November 28 social media turned it into "AI broke RSA-2048". On November 30 Anthropic published four lattice-cryptography papers with Lean 4 formalization, targeting Module-LWE, the mathematical basis of ML-KEM and ML-DSA, unrelated to RSA factoring. CIRG, a group of 21 cryptographers, assessed that even 2^1000 quantum operations falls far short of the cost required for the minimum parameter set, concluding "falls far short of compromising the current NIST standards", and recommended continuing the PQC migration. RSA Security called the rumor "unfounded" on December 3. As of December 5, neither RSA-1024 nor RSA-2048 has been factored. The largest public factorization record is RSA-896 on September 19, done with conventional CADO-NFS plus GPUs; no faster algorithm was found.

A December 5 joint statement from OpenAI and Anthropic confirmed that testing of unreleased models found underlying mathematical weaknesses in "some cryptography that protects the internet". The weaknesses had always existed, do not affect NIST PQC standards, and pose no immediate threat to the public. Neither named an algorithm nor published a method. The FT reported that RSA was not involved; the labs did not confirm. The affected algorithms have not been publicly named to date.

The real constraint is the policy timeline. The final NIST IR 8547 (2026-10-27) deprecates all approved-strength RSA, ECDSA, EdDSA, DH, and ECDH after 2030 and disallows them under NIST standards after 2035. EO 14412 and OMB M-26-15 require federal high-value systems to complete PQ key establishment by 2030-12-31 and PQ signatures by 2031-12-31. NIST recommends ML-KEM-768 as the default parameter set. CERT-In CIAD-2026-0063 recommends ML-KEM-1024 for key establishment, X25519MLKEM768 hybrid for external interfaces, and ML-DSA-87 for signatures.

Coffer's choice: the PQ hybrid recipient from age v1.3.0+ handles the public-key layer, and ChaCha20-Poly1305 handles the symmetric layer. The symmetric layer is unaffected by this incident; AES-256 and ChaCha20-Poly1305 retain roughly 128 bits of post-quantum margin under Grover. No new RSA or ECC long-term trust anchor is introduced, and no cryptography is implemented in-house. The ciphertext format carries an algorithm identifier, and meta's `schema_version` and the template version evolve independently. On algorithm change, set a dual-read window and a bounded profile to guarantee crypto-agility. The "harvest now, decrypt later" risk of a public repo is covered by the PQ layer.
