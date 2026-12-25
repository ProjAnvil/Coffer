# Coffer TypeScript SDK

Native PQ hybrid decryption with `age-encryption` 0.3.1. Node.js 20+, Bun,
Deno. ESM only.

## Install

```bash
npm install https://github.com/ProjAnvil/Coffer/releases/download/typescript-sdk-v0.3.0/projanvil-coffer-0.3.0.tgz
```

npm has no subdirectory syntax for git dependencies, so the SDK ships as a `.tgz` release asset. The tag is `typescript-sdk-vX.Y.Z` without a slash because it is part of the download URL.

```ts
import { load } from "@projanvil/coffer"

const res = await load({
  profile: "deepseek-v4",
  repo: "ProjAnvil/coffer-vault",
  commit: "1dbce2be8a82460cfc48da7784b4039042214bca",
})
console.log(res.values["api-key"])
```

`coffer.yaml` in the working directory is used when the three options are
omitted. Identity comes from `$COFFER_IDENTITY` or
`~/.config/coffer/identity`. Token comes from `$COFFER_TOKEN` or
`$GITHUB_TOKEN`. `applyEnv` copies selected fields into `process.env`.

`fetchFile` overrides the GitHub fetcher for tests. `minVersions` sets a
per-field version floor to reject rollback.

Test: `cd sdks/typescript && npm install && npm test`
