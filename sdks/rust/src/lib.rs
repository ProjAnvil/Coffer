//! Coffer consumer SDK for Rust.
//!
//! Fetches ciphertext from a pinned commit, decrypts in memory with the age
//! CLI v1.4.0+ (PQ hybrid stanza support), validates envelopes, returns values.
//! No secret value is written to disk. If the caller supplies identity content
//! instead of a path, a 0600 temporary file is created for the CLI and removed.

use std::collections::HashMap;
use std::env;
use std::fmt;
use std::fs;
use std::io::Write;
use std::path::PathBuf;
use std::process::{Command, Stdio};

use base64::Engine;
use serde::Deserialize;

pub const FIELDS: [&str; 4] = ["mode", "baseUrl", "api-key", "model"];

#[derive(Debug)]
pub struct CofferError(pub String);

impl fmt::Display for CofferError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl std::error::Error for CofferError {}

fn err(s: impl Into<String>) -> CofferError {
    CofferError(s.into())
}

#[derive(Debug, Clone)]
pub struct Result {
    pub profile: String,
    pub template: String,
    pub values: HashMap<String, String>,
    pub versions: HashMap<String, i64>,
}

impl Result {
    pub fn get(&self, field: &str) -> Option<&str> {
        self.values.get(field).map(String::as_str)
    }
    pub fn apply_env(&self, mapping: &[(&str, &str)]) {
        for (field, name) in mapping {
            if let Some(v) = self.values.get(*field) {
                env::set_var(name, v);
            }
        }
    }
}

#[derive(Default, Clone)]
pub struct Options {
    pub config_path: Option<PathBuf>,
    pub profile: Option<String>,
    pub repo: Option<String>,
    pub commit: Option<String>,
    pub identity: Option<String>,
    pub token: Option<String>,
    pub api_base: Option<String>,
    pub age_bin: Option<String>,
    pub min_versions: HashMap<String, i64>,
}

#[derive(Clone)]
pub struct Config {
    pub profile: String,
    pub repo: String,
    pub commit: String,
}

pub trait Fetcher {
    fn fetch(&self, path: &str) -> std::result::Result<Vec<u8>, CofferError>;
}

#[derive(Deserialize)]
struct Meta {
    profile: String,
    template: MetaTemplate,
}

#[derive(Deserialize)]
struct MetaTemplate {
    id: String,
    version: i64,
    fields: Vec<String>,
}

#[derive(Deserialize)]
struct Envelope {
    profile: String,
    field: String,
    value: String,
    version: i64,
}

/// Load a profile with the default GitHub fetcher.
pub fn load(opts: &Options) -> std::result::Result<Result, CofferError> {
    let cfg = resolve_config(opts)?;
    let f = GitHubFetcher::new(&cfg, opts);
    load_with(opts, &cfg, &f)
}

/// Load a profile with an injected fetcher. Used by tests.
pub fn load_with(
    opts: &Options,
    cfg: &Config,
    f: &dyn Fetcher,
) -> std::result::Result<Result, CofferError> {
    let identity = resolve_identity(opts)?;
    let age = resolve_age_bin(opts)?;
    let meta_raw = f.fetch(&format!("{}.meta", cfg.profile))?;
    let meta: Meta = serde_json::from_slice(&meta_raw).map_err(|e| err(format!("parse meta: {e}")))?;
    check_meta(&meta, &cfg.profile)?;

    let mut out = Result {
        profile: cfg.profile.clone(),
        template: meta.template.id.clone(),
        values: HashMap::new(),
        versions: HashMap::new(),
    };
    for field in FIELDS {
        let cipher = f.fetch(&format!("{}.{}.coffer", cfg.profile, field))?;
        let plain = decrypt(&age, &identity, &cipher)?;
        let env: Envelope =
            serde_json::from_slice(&plain).map_err(|e| err(format!("{field}: parse envelope: {e}")))?;
        if env.profile != cfg.profile || env.field != field {
            return Err(err(format!(
                "{field}: envelope mismatch: got {}/{}, want {}/{}",
                env.profile, env.field, cfg.profile, field
            )));
        }
        if env.version < 1 {
            return Err(err(format!("{field}: invalid version {}", env.version)));
        }
        if let Some(min) = opts.min_versions.get(field) {
            if env.version < *min {
                return Err(err(format!(
                    "{field}: version {} below floor {}", env.version, min
                )));
            }
        }
        out.values.insert(field.to_string(), env.value);
        out.versions.insert(field.to_string(), env.version);
    }
    Ok(out)
}

/// Build and validate the config used by `load_with`.
pub fn resolve_config(opts: &Options) -> std::result::Result<Config, CofferError> {
    let use_file = opts.config_path.is_some()
        || (opts.profile.is_none() && opts.repo.is_none() && opts.commit.is_none());
    let mut cfg = if use_file {
        let p = opts.config_path.clone().unwrap_or_else(|| PathBuf::from("coffer.yaml"));
        let text = fs::read_to_string(&p).map_err(|e| err(format!("read project config: {e}")))?;
        parse_project_config(&text)?
    } else {
        Config {
            profile: opts.profile.clone().unwrap_or_default(),
            repo: opts.repo.clone().unwrap_or_default(),
            commit: opts.commit.clone().unwrap_or_default(),
        }
    };
    if cfg.profile.is_empty() || cfg.commit.is_empty() {
        return Err(err("profile and commit are required"));
    }
    let parts: Vec<&str> = cfg.repo.split('/').collect();
    if parts.len() != 2 || parts[0].is_empty() || parts[1].is_empty() {
        return Err(err(format!("invalid repo {:?}: want owner/repo", cfg.repo)));
    }
    if cfg.commit.len() != 40 || !cfg.commit.bytes().all(|b| b.is_ascii_hexdigit()) {
        return Err(err(format!("invalid commit {:?}: want 40 hex chars", cfg.commit)));
    }
    cfg.commit = cfg.commit.to_ascii_lowercase();
    Ok(cfg)
}

/// Minimal reader for the three-key coffer.yaml.
pub fn parse_project_config(text: &str) -> std::result::Result<Config, CofferError> {
    let mut map: HashMap<String, String> = HashMap::new();
    for raw in text.lines() {
        let line = raw.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let (k, v) = line.split_once(':').ok_or_else(|| err(format!("invalid config line: {raw}")))?;
        map.insert(k.trim().to_string(), v.trim().trim_matches('"').trim_matches('\'').to_string());
    }
    Ok(Config {
        profile: map.remove("profile").unwrap_or_default(),
        repo: map.remove("repo").unwrap_or_default(),
        commit: map.remove("commit").unwrap_or_default(),
    })
}

enum Identity {
    Path(PathBuf),
    Content(String),
}

fn resolve_identity(opts: &Options) -> std::result::Result<Identity, CofferError> {
    let reference = opts
        .identity
        .clone()
        .or_else(|| env::var("COFFER_IDENTITY").ok())
        .unwrap_or_default();
    // age-keygen files may have comment lines before the key.
    let is_content = reference.contains("AGE-SECRET-KEY-")
        && (reference.contains('\n') || reference.starts_with("AGE-SECRET-KEY-"));
    if is_content {
        return Ok(Identity::Content(reference));
    }
    if !reference.is_empty() {
        return Ok(Identity::Path(PathBuf::from(reference)));
    }
    let home = env::var("HOME").map_err(|e| err(format!("HOME: {e}")))?;
    Ok(Identity::Path(PathBuf::from(home).join(".config/coffer/identity")))
}

fn resolve_age_bin(opts: &Options) -> std::result::Result<String, CofferError> {
    if let Some(p) = &opts.age_bin {
        return Ok(p.clone());
    }
    if let Ok(p) = env::var("COFFER_AGE_BIN") {
        let path = PathBuf::from(&p);
        return Ok(if path.is_dir() {
            path.join("age").to_string_lossy().into_owned()
        } else {
            p
        });
    }
    Ok("age".to_string())
}

fn decrypt(age: &str, identity: &Identity, cipher: &[u8]) -> std::result::Result<Vec<u8>, CofferError> {
    let mut tmp: Option<tempfile::NamedTempFile> = None;
    let path: PathBuf = match identity {
        Identity::Path(p) => p.clone(),
        Identity::Content(c) => {
            let mut f = tempfile::NamedTempFile::new().map_err(|e| err(format!("temp identity: {e}")))?;
            f.write_all(c.as_bytes())
                .map_err(|e| err(format!("write temp identity: {e}")))?;
            fs::set_permissions(f.path(), std::os::unix::fs::PermissionsExt::from_mode(0o600))
                .map_err(|e| err(format!("chmod temp identity: {e}")))?;
            let p = f.path().to_path_buf();
            tmp = Some(f);
            p
        }
    };
    let mut child = Command::new(age)
        .args(["--decrypt", "-i"])
        .arg(&path)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| err(format!("spawn age CLI: {e}")))?;
    child
        .stdin
        .as_mut()
        .ok_or_else(|| err("no stdin"))?
        .write_all(cipher)
        .map_err(|e| err(format!("write ciphertext: {e}")))?;
    let out = child
        .wait_with_output()
        .map_err(|e| err(format!("wait age CLI: {e}")))?;
    drop(tmp);
    if !out.status.success() {
        return Err(err(format!(
            "decrypt failed: {}",
            String::from_utf8_lossy(&out.stderr).trim()
        )));
    }
    Ok(out.stdout)
}

fn check_meta(m: &Meta, profile: &str) -> std::result::Result<(), CofferError> {
    if m.profile != profile {
        return Err(err(format!(
            "meta profile mismatch: got {}, want {}", m.profile, profile
        )));
    }
    if m.template.id != "llm" || m.template.version != 1 {
        return Err(err(format!(
            "unsupported template {} v{}", m.template.id, m.template.version
        )));
    }
    if m.template.fields.len() != FIELDS.len()
        || m.template.fields.iter().zip(FIELDS).any(|(a, b)| a != b)
    {
        return Err(err("meta fields do not match llm v1"));
    }
    Ok(())
}

/// Two-step binary-safe fetcher: Contents API gives the blob sha, Blobs API gives bytes.
pub struct GitHubFetcher {
    base: String,
    repo: String,
    commit: String,
    token: String,
}

impl GitHubFetcher {
    pub fn new(cfg: &Config, opts: &Options) -> Self {
        let base = opts
            .api_base
            .clone()
            .or_else(|| env::var("COFFER_API_BASE").ok())
            .unwrap_or_else(|| "https://api.github.com".to_string());
        let token = opts
            .token
            .clone()
            .or_else(|| env::var("COFFER_TOKEN").ok())
            .or_else(|| env::var("GITHUB_TOKEN").ok())
            .unwrap_or_default();
        Self { base, repo: cfg.repo.clone(), commit: cfg.commit.clone(), token }
    }

    fn get_json(&self, url: &str) -> std::result::Result<serde_json::Value, CofferError> {
        let mut req = ureq::get(url)
            .set("Accept", "application/vnd.github+json")
            .set("X-GitHub-Api-Version", "2026-03-10");
        if !self.token.is_empty() {
            req = req.set("Authorization", &format!("Bearer {}", self.token));
        }
        req.call()
            .map_err(|e| err(format!("GitHub API for {url}: {e}")))?
            .into_json()
            .map_err(|e| err(format!("parse response: {e}")))
    }
}

impl Fetcher for GitHubFetcher {
    fn fetch(&self, path: &str) -> std::result::Result<Vec<u8>, CofferError> {
        let root = format!("{}/repos/{}", self.base, self.repo);
        let file = self.get_json(&format!("{root}/contents/{path}?ref={}", self.commit))?;
        let sha = file["sha"].as_str().unwrap_or("");
        if sha.len() != 40 || !sha.bytes().all(|b| b.is_ascii_hexdigit()) {
            return Err(err(format!("invalid blob sha {sha:?}")));
        }
        let blob = self.get_json(&format!("{root}/git/blobs/{sha}"))?;
        if blob["encoding"].as_str() != Some("base64") {
            return Err(err(format!("unexpected blob encoding {:?}", blob["encoding"])));
        }
        let b64 = blob["content"].as_str().unwrap_or("").replace('\n', "");
        base64::engine::general_purpose::STANDARD
            .decode(b64)
            .map_err(|e| err(format!("decode blob: {e}")))
    }
}
