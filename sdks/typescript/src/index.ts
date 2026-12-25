import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { Decrypter } from "age-encryption";

/** Pinned llm v1 template. Repo content cannot add fields. */
export const FIELDS = ["mode", "baseUrl", "api-key", "model"] as const;

export type Field = (typeof FIELDS)[number];

export interface ProjectConfig {
  profile: string;
  repo: string;
  commit?: string;
  branch?: string;
}

export function configRef(cfg: ProjectConfig): string {
  if (cfg.commit) return cfg.commit;
  return cfg.branch || "main";
}

const BRANCH_RE = /^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/;

function validateBranch(branch: string): void {
  if (
    !BRANCH_RE.test(branch) ||
    branch.includes("..") ||
    branch.includes("//") ||
    branch.includes("@{") ||
    branch.endsWith("/") ||
    branch.endsWith(".lock") ||
    branch.endsWith(".")
  ) {
    throw new Error(`invalid branch ${JSON.stringify(branch)}`);
  }
}

export interface LoadOptions extends Partial<ProjectConfig> {
  configPath?: string;
  identity?: string;
  token?: string;
  apiBase?: string;
  /** Injectable fetcher. Returns raw ciphertext bytes for a vault path. */
  fetchFile?: (path: string) => Promise<Uint8Array>;
  minVersions?: Partial<Record<string, number>>;
}

export interface Result {
  profile: string;
  template: string;
  values: Record<string, string>;
  versions: Record<string, number>;
}

interface Meta {
  profile: string;
  template: { id: string; version: number; fields: string[] };
}

interface Envelope {
  profile: string;
  field: string;
  value: string;
  version: number;
}

/** Load a profile and decrypt every field into memory. Nothing is written to disk. */
export async function load(options: LoadOptions = {}): Promise<Result> {
  const cfg = await resolveConfig(options);
  const identity = await resolveIdentity(options.identity);
  const fetchFile = options.fetchFile ?? githubFetcher(cfg, options);
  const decrypter = new Decrypter();
  for (const line of identity.split("\n")) {
    const s = line.trim();
    if (s !== "" && !s.startsWith("#")) decrypter.addIdentity(s);
  }

  const metaRaw = await fetchFile(cfg.profile + ".meta");
  const meta = parseMeta(JSON.parse(new TextDecoder().decode(metaRaw)), cfg.profile);

  const result: Result = {
    profile: cfg.profile,
    template: meta.template.id,
    values: {},
    versions: {},
  };
  for (const field of meta.template.fields) {
    const cipher = await fetchFile(`${cfg.profile}.${field}.coffer`);
    const plain = await decrypter.decrypt(cipher, "text");
    const env = parseEnvelope(JSON.parse(plain), cfg.profile, field);
    if (env.version < 1) throw new Error(`${field}: invalid version ${env.version}`);
    const floor = (options.minVersions as Record<string, number> | undefined)?.[field];
    if (floor !== undefined && env.version < floor) {
      throw new Error(`${field}: version ${env.version} below floor ${floor}`);
    }
    result.values[field] = env.value;
    result.versions[field] = env.version;
  }
  return result;
}

/** Copy selected fields into process.env. */
export function applyEnv(result: Result, mapping: Partial<Record<Field, string>>): void {
  for (const [field, name] of Object.entries(mapping)) {
    if (name && result.values[field] !== undefined) process.env[name] = result.values[field];
  }
}

async function resolveConfig(o: LoadOptions): Promise<ProjectConfig> {
  let cfg: ProjectConfig;
  if (
    o.configPath !== undefined ||
    (o.profile === undefined && o.repo === undefined && o.commit === undefined && o.branch === undefined)
  ) {
    const text = await readFile(o.configPath ?? "coffer.yaml", "utf8");
    cfg = parseProjectConfig(text);
  } else {
    cfg = {
      profile: o.profile ?? "",
      repo: o.repo ?? "",
      commit: o.commit || undefined,
      branch: o.branch || undefined,
    };
  }
  if (cfg.profile === "") throw new Error("profile is required");
  const parts = cfg.repo.split("/");
  if (parts.length !== 2 || parts[0] === "" || parts[1] === "") {
    throw new Error(`invalid repo ${JSON.stringify(cfg.repo)}: want owner/repo`);
  }
  if (cfg.commit !== undefined) {
    if (!/^[0-9a-f]{40}$/.test(cfg.commit)) {
      throw new Error(`invalid commit ${JSON.stringify(cfg.commit)}: want 40 hex chars`);
    }
  } else if (cfg.branch !== undefined) {
    validateBranch(cfg.branch);
  }
  return cfg;
}

/** Minimal YAML reader for coffer.yaml. */
export function parseProjectConfig(text: string): ProjectConfig {
  const out: Record<string, string> = {};
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    if (line === "" || line.startsWith("#")) continue;
    const i = line.indexOf(":");
    if (i < 0) throw new Error(`invalid config line: ${raw}`);
    out[line.slice(0, i).trim()] = line.slice(i + 1).trim().replace(/^["']|["']$/g, "");
  }
  return {
    profile: out.profile ?? "",
    repo: out.repo ?? "",
    ...(out.commit ? { commit: out.commit } : {}),
    ...(out.branch ? { branch: out.branch } : {}),
  };
}

async function resolveIdentity(explicit?: string): Promise<string> {
  let identity = explicit ?? process.env.COFFER_IDENTITY ?? "";
  // age-keygen files may have comment lines before the key. A path never
  // contains a newline or the key prefix.
  const isContent = identity.includes("AGE-SECRET-KEY-") &&
    (identity.includes("\n") || identity.startsWith("AGE-SECRET-KEY-"));
  if (identity !== "" && !isContent) {
    identity = await readFile(identity, "utf8");
  }
  if (identity === "") {
    identity = await readFile(join(homedir(), ".config", "coffer", "identity"), "utf8");
  }
  if (!identity.includes("AGE-SECRET-KEY-")) throw new Error("no age identity found; run 'coffer init' first");
  return identity;
}

function parseMeta(m: Meta, profile: string): Meta {
  if (m.profile !== profile) throw new Error(`meta profile mismatch: got ${m.profile}, want ${profile}`);
  // The pinned llm v1 template keeps its compile-time field list; any
  // other id reads its fields from the commit-pinned meta itself
  // (free-form --fields profiles). The pin defines the surface either way.
  if (m.template.id === "llm") {
    if (m.template.fields.length !== FIELDS.length || FIELDS.some((f, i) => m.template.fields[i] !== f)) {
      throw new Error("meta fields do not match llm v1");
    }
  } else if (m.template.fields.length === 0) {
    throw new Error("meta carries no field list");
  }
  return m;
}

function parseEnvelope(e: Envelope, profile: string, field: string): Envelope {
  if (e.profile !== profile || e.field !== field) {
    throw new Error(`envelope mismatch: got ${e.profile}/${e.field}, want ${profile}/${field}`);
  }
  return e;
}

/** Two-step binary-safe fetcher: Contents API gives the blob sha, Blobs API gives bytes. */
export function githubFetcher(cfg: ProjectConfig, o: LoadOptions): (path: string) => Promise<Uint8Array> {
  const base = o.apiBase ?? process.env.COFFER_API_BASE ?? "https://api.github.com";
  const token = o.token ?? process.env.COFFER_TOKEN ?? process.env.GITHUB_TOKEN ?? "";
  const headers: Record<string, string> = {
    Accept: "application/vnd.github+json",
    "X-GitHub-Api-Version": "2026-03-10",
  };
  if (token !== "") headers.Authorization = `Bearer ${token}`;

  const getJSON = async (url: string): Promise<any> => {
    const resp = await fetch(url, { headers });
    if (!resp.ok) throw new Error(`GitHub API ${resp.status} for ${url}`);
    return resp.json();
  };

  return async (path: string): Promise<Uint8Array> => {
    const root = `${base}/repos/${cfg.repo}`;
    const ref = encodeURIComponent(configRef(cfg));
    const file = await getJSON(`${root}/contents/${path}?ref=${ref}`);
    if (typeof file.sha !== "string" || file.sha.length !== 40) throw new Error(`invalid blob sha ${file.sha}`);
    const blob = await getJSON(`${root}/git/blobs/${file.sha}`);
    if (blob.encoding !== "base64") throw new Error(`unexpected blob encoding ${blob.encoding}`);
    const b64 = String(blob.content).replace(/\n/g, "");
    return Uint8Array.from(Buffer.from(b64, "base64"));
  };
}
