# Coffer Go SDK

Native PQ hybrid decryption with `filippo.io/age` v1.4.0. No external binary.

## Install

```bash
go get github.com/ProjAnvil/coffer/sdks/go@v0.3.0
```

The tag must be `sdks/go/vX.Y.Z`. Go requires the directory prefix for a module in a repository subdirectory. The root `vX.Y.Z` tag releases the CLI only.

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

`coffer.yaml` in the working directory is used when the three options are
omitted. Identity comes from `$COFFER_IDENTITY` or
`~/.config/coffer/identity`. Token comes from `$COFFER_TOKEN` or
`$GITHUB_TOKEN`. `ApplyEnv` copies selected fields into `process.env`.

`Options.Fetcher` overrides the GitHub fetcher for tests. `Options.MinVersions`
sets a per-field version floor to reject rollback.

Test: `cd sdks/go && go test ./...`
