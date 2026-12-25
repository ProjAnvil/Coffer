import assert from "node:assert/strict";
import { createServer, type Server } from "node:http";
import { test } from "node:test";
import {
  Encrypter,
  generateHybridIdentity,
  identityToRecipient,
} from "age-encryption";
import {
  FIELDS,
  applyEnv,
  configRef,
  githubFetcher,
  load,
  parseProjectConfig,
  type Result,
} from "./index.js";

const TEST_COMMIT = "9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3";
const VALUES: Record<string, string> = {
  mode: "openai",
  baseUrl: "https://api.deepseek.com/v1",
  "api-key": "sk-fixture-key-1234567890",
  model: "deepseek-v4",
};

interface Fixture {
  identity: string;
  files: Map<string, Uint8Array>;
}

async function fixture(): Promise<Fixture> {
  const identity = await generateHybridIdentity();
  const recipient = await identityToRecipient(identity);
  const enc = new Encrypter();
  enc.addRecipient(recipient);
  const files = new Map<string, Uint8Array>();
  files.set(
    "demo.meta",
    Buffer.from(
      JSON.stringify({
        schema_version: 1,
        profile: "demo",
        template: { id: "llm", version: 1, fields: [...FIELDS] },
        version: 1,
      }),
    ),
  );
  for (const field of FIELDS) {
    const envelope = JSON.stringify({
      profile: "demo",
      field,
      value: VALUES[field],
      version: 1,
      updated_at: "2026-12-18T00:00:00Z",
    });
    files.set(`demo.${field}.coffer`, await enc.encrypt(envelope));
  }
  return { identity, files };
}

function fakeFetch(f: Fixture, calls?: string[]) {
  return async (path: string): Promise<Uint8Array> => {
    calls?.push(path);
    const b = f.files.get(path);
    if (!b) throw new Error(`missing ${path}`);
    return b;
  };
}

test("load decrypts every field into memory", async () => {
  const f = await fixture();
  const calls: string[] = [];
  const res = await load({
    profile: "demo",
    repo: "o/r",
    commit: TEST_COMMIT,
    identity: f.identity,
    fetchFile: fakeFetch(f, calls),
  });
  assert.equal(res.profile, "demo");
  assert.equal(res.template, "llm");
  for (const field of FIELDS) {
    assert.equal(res.values[field], VALUES[field]);
    assert.equal(res.versions[field], 1);
  }
  assert.deepEqual(calls, ["demo.meta", ...FIELDS.map((x) => `demo.${x}.coffer`)]);
  applyEnv(res, { "api-key": "OPENAI_API_KEY" });
  assert.equal(process.env.OPENAI_API_KEY, VALUES["api-key"]);
});

test("load rejects tampering", async () => {
  const f = await fixture();
  const base = { profile: "demo", repo: "o/r", commit: TEST_COMMIT, identity: f.identity };
  await assert.rejects(load({ ...base, profile: "other", fetchFile: fakeFetch(f) }));
  await assert.rejects(load({ ...base, commit: "abc", fetchFile: fakeFetch(f) }));
  await assert.rejects(load({ ...base, minVersions: { "api-key": 2 }, fetchFile: fakeFetch(f) }));

  const corrupt = await fixture();
  const b = corrupt.files.get("demo.api-key.coffer")!;
  b[b.length - 5] ^= 0xff;
  await assert.rejects(load({ ...base, identity: corrupt.identity, fetchFile: fakeFetch(corrupt) }));

  const swapped = await fixture();
  swapped.files.set("demo.model.coffer", swapped.files.get("demo.api-key.coffer")!);
  await assert.rejects(load({ ...base, identity: swapped.identity, fetchFile: fakeFetch(swapped) }));

  const injected = await fixture();
  injected.files.set(
    "demo.meta",
    Buffer.from(JSON.stringify({ profile: "demo", template: { id: "llm", version: 1, fields: ["mode", "baseUrl", "api-key", "evil"] } })),
  );
  await assert.rejects(load({ ...base, identity: injected.identity, fetchFile: fakeFetch(injected) }));
});

test("parseProjectConfig handles the three keys", () => {
  assert.deepEqual(parseProjectConfig(`profile: demo\nrepo: o/r\ncommit: ${TEST_COMMIT}\n`), {
    profile: "demo",
    repo: "o/r",
    commit: TEST_COMMIT,
  });
  const branch = parseProjectConfig("profile: demo\nrepo: o/r\nbranch: users/alice\n");
  assert.deepEqual(branch, { profile: "demo", repo: "o/r", branch: "users/alice" });
  assert.equal(configRef(branch), "users/alice");
  assert.equal(configRef({ profile: "demo", repo: "o/r" }), "main");
  assert.throws(() => parseProjectConfig("not a mapping"));
});

test("githubFetcher uses the binary-safe two-step path", async () => {
  const cipher = new Uint8Array([0, 255, 254, 128, 1]);
  const sha = "6abd0cbc9d4d66c1d69ece0b92b71fa3742be26a";
  let contents = 0;
  let blobs = 0;
  const server: Server = createServer((req, res) => {
    const url = req.url ?? "";
    if (url.includes("/contents/")) {
      contents++;
      assert.match(url, new RegExp(`ref=${TEST_COMMIT}`));
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ sha }));
    } else if (url.includes("/git/blobs/")) {
      blobs++;
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ encoding: "base64", content: Buffer.from(cipher).toString("base64") }));
    } else {
      res.statusCode = 404;
      res.end();
    }
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const addr = server.address();
  if (typeof addr === "string" || addr === null) throw new Error("no port");
  try {
    const cfg = { profile: "demo", repo: "o/r", commit: TEST_COMMIT };
    const fetchFile = githubFetcher(cfg, { apiBase: `http://127.0.0.1:${addr.port}`, token: "t" });
    const got = await fetchFile("demo.api-key.coffer");
    assert.deepEqual(got, cipher);
    assert.equal(contents, 1);
    assert.equal(blobs, 1);
  } finally {
    server.close();
  }
});

test("real vault", { skip: process.env.COFFER_SDK_E2E !== "1" }, async () => {
  const commit = process.env.COFFER_SDK_COMMIT;
  assert.ok(commit, "set COFFER_SDK_COMMIT to the vault head sha");
  const res: Result = await load({
    profile: "deepseek-v4",
    repo: "ProjAnvil/coffer-vault",
    commit,
    token: process.env.COFFER_TOKEN,
  });
  assert.equal(res.values["api-key"], "sk-demo-deepseek-key-1234567890");
  assert.equal(res.values.mode, "openai");
  assert.equal(res.values.model, "deepseek-chat");
});
