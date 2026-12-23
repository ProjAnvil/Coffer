import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { load, type LoadOptions, type ProjectConfig } from "./index.js";

/** One ${coffer:<key>} expression; foreign ${...} forms are left alone. */
const COFFER_EXPR = /\$\{coffer:([A-Za-z0-9_.-]+)\}/g;

export interface EnvExpander {
  /** Replaces every ${coffer:<key>} with its decrypted value. */
  expand(text: string): Promise<string>;
  /**
   * Reads a .env-format file and returns its key→value map with every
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

  async function lookup(key: string): Promise<string> {
    const dot = key.indexOf(".");
    const [profile, field] =
      dot > 0 && dot < key.length - 1 ? [key.slice(0, dot), key.slice(dot + 1)] : [(await pinnedConfig()).profile, key];
    if (!loaded.has(profile)) {
      let loadOpts: LoadOptions;
      if ((await pinnedConfig()).profile === profile) {
        loadOpts = { ...opts }; // config file carries repo+commit+profile
      } else {
        const p = await pinnedConfig();
        loadOpts = { ...options, profile, repo: p.repo, commit: p.commit };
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

/** Minimal YAML reader for the three flat coffer.yaml fields. */
function parseYamlProject(raw: string): ProjectConfig {
  const cfg: Partial<ProjectConfig> = {};
  for (const line of raw.split("\n")) {
    const m = /^([a-z]+):\s*(\S+)\s*$/.exec(line.trim());
    if (!m) continue;
    if (m[1] === "profile" || m[1] === "repo" || m[1] === "commit") {
      (cfg as Record<string, string>)[m[1]!] = m[2]!;
    }
  }
  if (!cfg.profile || !cfg.repo || !cfg.commit) {
    throw new Error(`coffer: incomplete project config:\n${raw}`);
  }
  return cfg as ProjectConfig;
}
