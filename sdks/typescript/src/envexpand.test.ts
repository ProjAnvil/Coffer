import assert from "node:assert/strict";
import { mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { newEnvExpander } from "./envexpand.js";
import { type LoadOptions } from "./index.js";

// Fixture: two profiles (app, shared) with fields SECRET and SUFFIX,
// served from an in-memory fetcher - no network, no disk vault.
async function fixture(): Promise<{ dir: string; opts: LoadOptions }> {
  const dir = await mkdtemp(join(tmpdir(), "coffer-env-"));
  const { generateHybridIdentity, identityToRecipient, Encrypter } = await import("age-encryption");
  const identity = (await generateHybridIdentity()) as unknown as string;
  const recipient = await identityToRecipient(identity);
  const opts: LoadOptions = { identity };
  const files = new Map<string, Uint8Array>();
  for (const profile of ["app", "shared", "alice-smith"]) {
    const meta = {
      schema_version: 1,
      profile,
      template: { id: "custom", version: 1, fields: ["SECRET", "SUFFIX"] },
      version: 1,
    };
    files.set(
      `${profile}.meta`,
      new TextEncoder().encode(JSON.stringify(meta)),
    );
    for (const field of ["SECRET", "SUFFIX"]) {
      const env = {
        profile,
        field,
        value: `${profile}-${field}-value`,
        version: 1,
        updated_at: "2026-12-24T00:00:00Z",
      };
      const e = new Encrypter();
      e.addRecipient(recipient);
      files.set(`${profile}.${field}.coffer`, await e.encrypt(new TextEncoder().encode(JSON.stringify(env))));
    }
  }
  opts.fetchFile = async (path: string) => {
    const b = files.get(path);
    if (!b) throw new Error(`no fixture file ${path}`);
    return b;
  };
  await writeFile(join(dir, "coffer.yaml"), `profile: app\nrepo: o/r\ncommit: ${"9".repeat(40)}\n`);
  return { dir, opts };
}

test("expand: pinned + cross-profile + foreign pass-through", async () => {
  const { dir, opts } = await fixture();
  const e = newEnvExpander(dir, opts);
  const out = await e.expand("pre-${coffer:SECRET}-mid-${coffer:shared.SUFFIX}-post");
  assert.equal(out, "pre-app-SECRET-value-mid-shared-SUFFIX-value-post");
  assert.equal(await e.expand("${HOME}/x"), "${HOME}/x");
});

test("resolveEnvFile: mixed plain and expressions", async () => {
  const { dir, opts } = await fixture();
  const envPath = join(dir, "test.env");
  await writeFile(envPath, "# comment\n\nPLAIN=as-is\nMIX=${coffer:SECRET}-${coffer:shared.SUFFIX}\nCROSS=${coffer:shared.SECRET}\n");
  const kv = await newEnvExpander(dir, opts).resolveEnvFile(envPath);
  assert.deepEqual(Object.keys(kv).sort(), ["CROSS", "MIX", "PLAIN"]);
  assert.equal(kv.PLAIN, "as-is");
  assert.equal(kv.MIX, "app-SECRET-value-shared-SUFFIX-value");
  assert.equal(kv.CROSS, "shared-SECRET-value");
});

test("expand: @USER variable", async () => {
  const { dir, opts } = await fixture();
  const prev = process.env.COFFER_USER;
  process.env.COFFER_USER = "Alice_Smith";
  try {
    const e = newEnvExpander(dir, opts);
    assert.equal(await e.expand("${coffer:@USER.SECRET}"), "alice-smith-SECRET-value");
    await assert.rejects(e.expand("${coffer:@FOO.SECRET}"), /unknown variable/);
    await assert.rejects(e.expand("${coffer:app.@USER}"), /has no field/);
  } finally {
    if (prev === undefined) delete process.env.COFFER_USER;
    else process.env.COFFER_USER = prev;
  }
});

test("missing field is a loud error", async () => {
  const { dir, opts } = await fixture();
  const envPath = join(dir, "bad.env");
  await writeFile(envPath, "X=${coffer:NOPE}\n");
  await assert.rejects(newEnvExpander(dir, opts).resolveEnvFile(envPath), /NOPE/);
});
