import assert from "node:assert/strict";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { createServer, type Server } from "node:http";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { Encrypter, generateHybridIdentity, identityToRecipient } from "age-encryption";
import { newEnvExpander } from "./envexpand.js";
import { configRef, githubFetcher, load, parseProjectConfig, type LoadOptions } from "./index.js";

const COMMIT = "9".repeat(40);

async function makeFixture(profiles: string[]) {
  const dir = await mkdtemp(join(tmpdir(), "coffer-ts-feature-"));
  const identity = (await generateHybridIdentity()) as unknown as string;
  const recipient = await identityToRecipient(identity);
  const files = new Map<string, Uint8Array>();
  for (const profile of profiles) {
    const meta = {
      schema_version: 1,
      profile,
      template: { id: "custom", version: 1, fields: ["SECRET", "SUFFIX"] },
      version: 1,
    };
    files.set(`${profile}.meta`, new TextEncoder().encode(JSON.stringify(meta)));
    for (const field of ["SECRET", "SUFFIX"]) {
      const env = { profile, field, value: `${profile}-${field}-value`, version: 1 };
      const e = new Encrypter();
      e.addRecipient(recipient);
      files.set(`${profile}.${field}.coffer`, await e.encrypt(new TextEncoder().encode(JSON.stringify(env))));
    }
  }
  return { dir, identity, files };
}

function shaFor(name: string): string {
  // Deterministic 40-hex blob sha from the file name.
  let h = 0x811c9dc5;
  for (let i = 0; i < name.length; i++) {
    h ^= name.charCodeAt(i);
    h = Math.imul(h, 0x01000193) >>> 0;
  }
  return h.toString(16).padStart(8, "0").repeat(5);
}

test("configRef and parseProjectConfig cover commit, branch, both, and neither", () => {
  const commit = "a".repeat(40);
  assert.equal(configRef({ profile: "demo", repo: "o/r", commit }), commit);
  assert.equal(configRef({ profile: "demo", repo: "o/r", branch: "users/alice" }), "users/alice");
  assert.equal(configRef({ profile: "demo", repo: "o/r", commit, branch: "users/alice" }), commit);
  assert.equal(configRef({ profile: "demo", repo: "o/r" }), "main");

  assert.deepEqual(parseProjectConfig(`profile: demo\nrepo: o/r\ncommit: ${commit}\n`), {
    profile: "demo", repo: "o/r", commit,
  });
  assert.deepEqual(parseProjectConfig("profile: demo\nrepo: o/r\nbranch: users/alice\n"), {
    profile: "demo", repo: "o/r", branch: "users/alice",
  });
  assert.equal(configRef(parseProjectConfig(`profile: demo\nrepo: o/r\ncommit: ${commit}\nbranch: users/alice\n`)), commit);
  assert.equal(configRef(parseProjectConfig("profile: demo\nrepo: o/r\n")), "main");
});

test("load rejects invalid commits, branches, profile, and repo", async () => {
  const fetchFile = async () => new Uint8Array();
  const base: LoadOptions = { identity: "AGE-SECRET-KEY-PQ-1FAKE", fetchFile };
  for (const bad of [
    { ...base, commit: "abc" },
    { ...base, commit: "z".repeat(40) },
    { ...base, commit: "", branch: "bad..branch" },
    { ...base, commit: "", branch: "users/" },
    { ...base, commit: "", branch: "x.lock" },
    { ...base, commit: "", branch: "a//b" },
    { ...base, profile: "", commit: COMMIT },
    { ...base, repo: "bad", commit: COMMIT },
  ]) {
    await assert.rejects(load(bad));
  }
});

test("githubFetcher escapes branch ref with a slash", async () => {
  const cipher = new Uint8Array([0, 255, 254, 128, 1]);
  const sha = "6abd0cbc9d4d66c1d69ece0b92b71fa3742be26a";
  let rawQuery = "";
  const server: Server = createServer((req, res) => {
    if (req.url?.includes("/contents/")) {
      rawQuery = req.url.split("?")[1] ?? "";
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ sha }));
    } else if (req.url?.includes("/git/blobs/")) {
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
    const cfg = parseProjectConfig("profile: demo\nrepo: o/r\nbranch: users/alice\n");
    const got = await githubFetcher(cfg, { apiBase: `http://127.0.0.1:${addr.port}`, token: "t" })("demo.meta");
    assert.deepEqual(got, cipher);
    assert.match(rawQuery, /ref=users%2Falice/);
  } finally {
    server.close();
  }
});

test("EnvExpander cross-profile reads use the configured branch ref", async () => {
  const fx = await makeFixture(["app", "shared"]);
  const shaToBytes = new Map<string, Uint8Array>();
  for (const [name, bytes] of fx.files) shaToBytes.set(shaFor(name), bytes);
  const refs: string[] = [];
  const server: Server = createServer((req, res) => {
    const url = req.url ?? "";
    if (url.includes("/git/blobs/")) {
      const sha = url.split("/git/blobs/")[1] ?? "";
      const bytes = shaToBytes.get(sha);
      if (!bytes) { res.statusCode = 404; res.end(); return; }
      res.setHeader("Content-Type", "application/json");
      res.end(JSON.stringify({ encoding: "base64", content: Buffer.from(bytes).toString("base64") }));
      return;
    }
    const ref = new URL(url, "http://127.0.0.1").searchParams.get("ref") ?? "";
    refs.push(ref);
    const name = url.split("/contents/")[1]?.split("?")[0] ?? "";
    if (ref !== "users/alice" || !fx.files.has(name)) { res.statusCode = 404; res.end(); return; }
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ sha: shaFor(name) }));
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  const addr = server.address();
  if (typeof addr === "string" || addr === null) throw new Error("no port");
  try {
    await writeFile(join(fx.dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: users/alice\n");
    const e = newEnvExpander(fx.dir, { identity: fx.identity, token: "t", apiBase: `http://127.0.0.1:${addr.port}` });
    const out = await e.expand("${coffer:SECRET}-${coffer:shared.SUFFIX}");
    assert.equal(out, "app-SECRET-value-shared-SUFFIX-value");
    assert.equal(refs.length, 6);
    for (const ref of refs) assert.equal(ref, "users/alice");
  } finally {
    server.close();
  }
});

test("EnvExpander @USER precedence, normalization, prefix form, and failures", async () => {
  const fx = await makeFixture(["app", "shared", "alice-smith", "deepseek-alice-smith"]);
  await writeFile(join(fx.dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n");
  const home = await mkdtemp(join(tmpdir(), "coffer-ts-home-"));
  const prevHome = process.env.HOME;
  const prevUser = process.env.COFFER_USER;
  process.env.HOME = home;
  await mkdir(join(home, ".config", "coffer"), { recursive: true });
  await writeFile(join(home, ".config", "coffer", "config.yaml"), "user: Alice.Smith\n");

  try {
    const opts: LoadOptions = {
      identity: fx.identity,
      fetchFile: async (path: string) => {
        const b = fx.files.get(path);
        if (!b) throw new Error(`no fixture file ${path}`);
        return b;
      },
    };
    const e = newEnvExpander(fx.dir, opts);

    delete process.env.COFFER_USER;
    assert.equal(await e.expand("${coffer:@USER.SECRET}"), "alice-smith-SECRET-value");

    process.env.COFFER_USER = "Alice_Smith";
    assert.equal(await e.expand("${coffer:deepseek-@USER.SECRET}"), "deepseek-alice-smith-SECRET-value");

    const foreign = "${HOME}/x $HOME ${coffer:${USER}}";
    assert.equal(await e.expand(foreign), foreign);

    process.env.COFFER_USER = "...";
    await assert.rejects(e.expand("${coffer:@USER.SECRET}"), /cannot resolve user/);
    process.env.COFFER_USER = "alice-smith";
    await assert.rejects(e.expand("${coffer:@TEAM.SECRET}"), /unknown variable/);

    const envPath = join(fx.dir, "mixed.env");
    await writeFile(envPath, "PLAIN=as-is\nUSER_KEY=${coffer:@USER.SECRET}\nFOREIGN=${HOME}/x\n");
    const kv = await e.resolveEnvFile(envPath);
    assert.equal(kv.PLAIN, "as-is");
    assert.equal(kv.USER_KEY, "alice-smith-SECRET-value");
    assert.equal(kv.FOREIGN, "${HOME}/x");
  } finally {
    if (prevHome === undefined) delete process.env.HOME;
    else process.env.HOME = prevHome;
    if (prevUser === undefined) delete process.env.COFFER_USER;
    else process.env.COFFER_USER = prevUser;
  }
});

test("expression boundary forms pass through or fail loud", async () => {
  const fx = await makeFixture(["app", "shared"]);
  await writeFile(join(fx.dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n");
  const prev = process.env.COFFER_USER;
  process.env.COFFER_USER = "alice-smith";
  const opts: LoadOptions = {
    identity: fx.identity,
    fetchFile: async (path: string) => {
      const b = fx.files.get(path);
      if (!b) throw new Error(`no fixture file ${path}`);
      return b;
    },
  };
  try {
    const e = newEnvExpander(fx.dir, opts);
    for (const literal of [
      "${coffer:}", "${coffer:", "${coffer:${USER}.SECRET}", "${coffer:app/@USER.SECRET}",
      "$HOME", "${HOME}/x",
    ]) {
      assert.equal(await e.expand(literal), literal);
    }
    for (const bad of [
      "${coffer:.SECRET}", "${coffer:app.}", "${coffer:app..SECRET}",
      "${coffer:app.SECRET.extra}", "${coffer:@USER}", "${coffer:@USER1.SECRET}",
      "${coffer:@user.SECRET}",
    ]) {
      await assert.rejects(e.expand(bad));
    }
    assert.equal(await e.expand("${coffer:SECRET}|${coffer:SECRET}"), "app-SECRET-value|app-SECRET-value");

    // One-pass expansion: decrypted values containing ${...} are not re-expanded.
    const meta = JSON.parse(new TextDecoder().decode(fx.files.get("app.meta")!));
    meta.template.fields.push("INJECT");
    fx.files.set("app.meta", new TextEncoder().encode(JSON.stringify(meta)));
    const enc = new Encrypter();
    enc.addRecipient(await identityToRecipient(fx.identity));
    const env = { profile: "app", field: "INJECT", value: "${coffer:SECRET}-${HOME}", version: 1 };
    fx.files.set("app.INJECT.coffer", await enc.encrypt(new TextEncoder().encode(JSON.stringify(env))));
    assert.equal(await newEnvExpander(fx.dir, opts).expand("${coffer:INJECT}"), "${coffer:SECRET}-${HOME}");
  } finally {
    if (prev === undefined) delete process.env.COFFER_USER;
    else process.env.COFFER_USER = prev;
  }
});

test("fetcher rejects invalid sha, encoding, and API errors", async () => {
  const cases = [
    { name: "bad sha", status: 200, contents: '{"sha":"short"}', blob: "" },
    { name: "bad encoding", status: 200, contents: `{"sha":"${"a".repeat(40)}"}`, blob: '{"encoding":"utf8"}' },
    { name: "404", status: 404, contents: "", blob: "" },
    { name: "500", status: 500, contents: "", blob: "" },
  ];
  for (const tc of cases) {
    const server: Server = createServer((req, res) => {
      if (tc.status !== 200) { res.statusCode = tc.status; res.end(); return; }
      res.setHeader("Content-Type", "application/json");
      res.end(req.url?.includes("/contents/") ? tc.contents : tc.blob);
    });
    await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
    const addr = server.address();
    if (typeof addr === "string" || addr === null) throw new Error("no port");
    try {
      const cfg = parseProjectConfig("profile: demo\nrepo: o/r\nbranch: main\n");
      const fetch = githubFetcher(cfg, { apiBase: `http://127.0.0.1:${addr.port}`, token: "t" });
      await assert.rejects(fetch("demo.meta"), tc.name);
    } finally {
      server.close();
    }
  }
});

test("minVersions floor works on branch reads", async () => {
  const fx = await makeFixture(["app"]);
  const fetchFile = async (path: string) => {
    const b = fx.files.get(path);
    if (!b) throw new Error(`no fixture file ${path}`);
    return b;
  };
  const base = { profile: "app", repo: "o/r", branch: "users/alice", identity: fx.identity, fetchFile };
  await load(base);
  await load({ ...base, minVersions: { SECRET: 1 } });
  await assert.rejects(load({ ...base, minVersions: { SECRET: 2 } }));
});
