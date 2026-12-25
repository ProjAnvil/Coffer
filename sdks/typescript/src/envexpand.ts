import { readFile } from "node:fs/promises";
import { homedir, userInfo } from "node:os";
import { join } from "node:path";
import { load, type LoadOptions, type ProjectConfig } from "./index.js";

/** One ${coffer:<key>} expression; foreign ${...} forms are left alone. */
const COFFER_EXPR = /\$\{coffer:([A-Za-z0-9_@.-]+)\}/g;
const VAR_EXPR = /@([A-Za-z][A-Za-z0-9_]*)/g;
const KEY_RE = /^[A-Za-z0-9_.-]+$/;
const PROFILE_RE = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const FIELD_RE = /^[A-Za-z][A-Za-z0-9_-]*$/;

/** Resolves @USER from COFFER_USER, local config, or the OS user name. */
async function resolveUser(): Promise<string> {
  let raw = (process.env.COFFER_USER ?? "").trim();
  if (!raw) {
    try {
      const text = await readFile(join(homedir(), ".config", "coffer", "config.yaml"), "utf8");
      const m = /^user:\s*(\S+)\s*$/m.exec(text.trim());
      if (m) raw = m[1]!.replace(/^["']|["']$/g, "");
    } catch {
      // No local config; fall through to OS user name.
    }
  }
  if (!raw) {
    try {
      raw = userInfo().username;
    } catch {
      raw = "";
    }
  }
  if (/[^\x00-\x7F]/.test(raw)) {
    throw new Error(`coffer: cannot resolve user ${JSON.stringify(raw)}: non-ASCII`);
  }
  const u = raw
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  if (!PROFILE_RE.test(u)) {
    throw new Error(`coffer: cannot resolve user ${JSON.stringify(raw)}: set COFFER_USER`);
  }
  return u;
}

async function expandKeyVars(key: string): Promise<string> {
  let user = "";
  let out = "";
  let last = 0;
  for (const m of key.matchAll(VAR_EXPR)) {
    out += key.slice(last, m.index);
    if (m[1] !== "USER") {
      throw new Error(`coffer: unknown variable ${JSON.stringify(m[0])}`);
    }
    if (!user) user = await resolveUser();
    out += user;
    last = m.index! + m[0].length;
  }
  out += key.slice(last);
  if (!KEY_RE.test(out)) throw new Error(`coffer: invalid key ${JSON.stringify(key)}`);
  return out;
}

export interface EnvExpander {
  /** Replaces every ${coffer:<key>} with its decrypted value. */
  expand(text: string): Promise<string>;
  /**
   * Reads a .env-format file and returns its key-to-value map with every
   * ${coffer:<key>} expression expanded. Comments and blank lines are
   * skipped; plain values pass through verbatim; a value may mix
   * expressions with literal text.
   */
  resolveEnvFile(path: string): Promise<Record<string, string>>;
}

/**
 * Builds an expander over a project directory (where coffer.yaml lives).
 * Profiles load once and are cached; plaintext stays in memory.
 *
 * Keys: `<field>` resolves against the pinned profile;
 * `<profile>.<field>` reads another profile at the same pinned commit
 * (a commit is a whole-vault snapshot).
 */
export function newEnvExpander(dir: string, options: LoadOptions = {}): EnvExpander {
  const configPath = join(dir, "coffer.yaml");
  const opts: LoadOptions = { ...options, configPath };
  let pinned: ProjectConfig | null = null;
  const loaded = new Map<string, Awaited<ReturnType<typeof load>>>();

  async function pinnedConfig(): Promise<ProjectConfig> {
    if (pinned) return pinned;
    const raw = await readFile(configPath, "utf8");
    const cfg = parseYamlProject(raw);
    pinned = cfg;
    return cfg;
  }

  async function lookup(rawKey: string): Promise<string> {
    const key = await expandKeyVars(rawKey);
    const dot = key.indexOf(".");
    const [profile, field] =
      dot > 0 && dot < key.length - 1 ? [key.slice(0, dot), key.slice(dot + 1)] : [(await pinnedConfig()).profile, key];
    if (!PROFILE_RE.test(profile) || !FIELD_RE.test(field)) {
      throw new Error(`coffer: invalid key ${JSON.stringify(key)}`);
    }
    if (!loaded.has(profile)) {
      let loadOpts: LoadOptions;
      if ((await pinnedConfig()).profile === profile) {
        loadOpts = { ...opts }; // config file carries repo+commit+profile
      } else {
        const p = await pinnedConfig();
        loadOpts = { ...options, profile, repo: p.repo, commit: p.commit, branch: p.branch };
      }
      loaded.set(profile, await load(loadOpts));
    }
    const res = loaded.get(profile)!;
    const v = res.values[field];
    if (v === undefined) {
      throw new Error(`coffer: profile ${JSON.stringify(profile)} has no field ${JSON.stringify(field)}`);
    }
    return v;
  }

  return {
    async expand(text: string): Promise<string> {
      const matches = [...text.matchAll(COFFER_EXPR)];
      if (matches.length === 0) return text;
      const values = await Promise.all(matches.map((m) => lookup(m[1]!)));
      let i = 0;
      return text.replace(COFFER_EXPR, () => values[i++]!);
    },
    async resolveEnvFile(path: string): Promise<Record<string, string>> {
      const raw = await readFile(path, "utf8");
      const out: Record<string, string> = {};
      for (const lineRaw of raw.split("\n")) {
        const line = lineRaw.trim();
        if (line === "" || line.startsWith("#")) continue;
        const eq = line.indexOf("=");
        if (eq <= 0) continue;
        const k = line.slice(0, eq).trim();
        out[k] = await this.expand(line.slice(eq + 1).trim());
      }
      return out;
    },
  };
}

/** Minimal YAML reader for the flat coffer.yaml fields. */
function parseYamlProject(raw: string): ProjectConfig {
  const cfg: Record<string, string> = {};
  for (const line of raw.split("\n")) {
    const m = /^([a-z]+):\s*(\S+)\s*$/.exec(line.trim());
    if (!m) continue;
    if (m[1] === "profile" || m[1] === "repo" || m[1] === "commit" || m[1] === "branch") {
      cfg[m[1]!] = m[2]!;
    }
  }
  if (!cfg.profile || !cfg.repo || (!cfg.commit && !cfg.branch)) {
    throw new Error(`coffer: incomplete project config:\n${raw}`);
  }
  return {
    profile: cfg.profile!,
    repo: cfg.repo!,
    commit: cfg.commit || undefined,
    branch: cfg.branch || undefined,
  };
}
