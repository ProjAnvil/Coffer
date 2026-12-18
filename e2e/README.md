# End-to-end test

Runs the real CLI against a real private GitHub vault. It is excluded from
`go test ./...` by the `e2e` build tag.

```bash
export COFFER_E2E=1
export COFFER_TOKEN="$(gh auth token)"          # Contents: read/write on the vault
export COFFER_VAULT_REPO=ProjAnvil/coffer-vault # optional, this is the default
export COFFER_E2E_PROFILE=e2e-llm               # optional, must not exist yet
make e2e
```

The test creates a temporary HOME, so it does not touch `~/.config/coffer`.
It performs: `init` (prompt-free vault address), `add --template llm`, remote
duplicate rejection, ciphertext inspection, `verify`, in-memory
`core.Load`, `set` rotation, commit-pin isolation and version-floor rollback
rejection.

Use a fresh `COFFER_E2E_PROFILE` for each run. The test skips if the profile
already exists; it does not delete remote files.
