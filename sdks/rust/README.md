# Coffer Rust SDK

Decryption uses the reference `age` CLI v1.4.0+ because the `age` crate 0.13.0
does not implement Coffer's `mlkem768x25519` stanza. Plaintext stays in the
Rust process memory.

## Install

```bash
cargo add coffer-sdk --git https://github.com/ProjAnvil/Coffer.git --tag sdks/rust/v0.3.0
```

Cargo scans the repository tree for the crate, so no subdirectory path is needed. The SDK tag is `sdks/rust/vX.Y.Z`.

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

`coffer.yaml` in the working directory is used when the three options are
omitted. Identity comes from `$COFFER_IDENTITY` (content or path) or
`$HOME/.config/coffer/identity`. Token comes from `$COFFER_TOKEN` or
`$GITHUB_TOKEN`. `Result::apply_env` copies selected fields into `process.env`.

Set `COFFER_AGE_BIN` to the directory containing `age` and `age-keygen`. If
identity is supplied as content, a 0600 temporary file is created for the CLI
and removed immediately.

`Fetcher` is a public trait; use `load_with` to inject a fake for tests.
`Options::min_versions` sets a per-field version floor.

Test: `cd sdks/rust && COFFER_AGE_BIN=/path/to/bin cargo test`
