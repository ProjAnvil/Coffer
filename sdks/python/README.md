# Coffer Python SDK

Zero Python dependencies. Decryption uses the reference `age` CLI v1.4.0+
because `pyrage` implements `mlkem768p256tag`, not Coffer's
`mlkem768x25519` stanza. Plaintext stays in Python process memory.

## Install

```bash
pip install "coffer-sdk @ git+https://github.com/ProjAnvil/Coffer.git@sdks/python/v0.3.0#subdirectory=sdks/python"
```

`#subdirectory=` points pip at the package root. The SDK tag is `sdks/python/vX.Y.Z`.

```python
from coffer import load

res = load(profile="deepseek-v4",
           repo="ProjAnvil/coffer-vault",
           commit="1dbce2be8a82460cfc48da7784b4039042214bca")
print(res.values["api-key"])
```

`coffer.yaml` in the working directory is used when the three options are
omitted. Identity comes from `$COFFER_IDENTITY` (content or path) or
`~/.config/coffer/identity`. Token comes from `$COFFER_TOKEN` or
`$GITHUB_TOKEN`. `apply_env` copies selected fields into `os.environ`.

Build the helper and point `COFFER_AGE_BIN` at its directory:

```bash
GOBIN=$(pwd)/sdks/testdata/bin go install filippo.io/age/cmd/age@v1.4.0
GOBIN=$(pwd)/sdks/testdata/bin go install filippo.io/age/cmd/age-keygen@v1.4.0
```

`fetcher` overrides the GitHub fetcher for tests. `min_versions` sets a
per-field version floor. If identity is supplied as content, a 0600 temporary
file is created for the CLI and removed immediately.

Test: `cd sdks/python && COFFER_AGE_BIN=/path/to/bin python3 -m unittest discover -s tests -v`
