//! EnvExpander: ${coffer:<key>} expression resolution over env files.

use std::collections::HashMap;
use std::fs;
use std::io::Write;
use std::process::{Command, Stdio};

use coffer_sdk::{EnvExpander, Fetcher, Options};

fn age_tools() -> Option<(String, String)> {
    if let Ok(d) = std::env::var("COFFER_AGE_BIN") {
        let age = format!("{d}/age");
        let keygen = format!("{d}/age-keygen");
        if fs::metadata(&age).is_ok() && fs::metadata(&keygen).is_ok() {
            return Some((age, keygen));
        }
    }
    let which = |name: &str| -> Option<String> {
        let out = Command::new("which").arg(name).output().ok()?;
        if !out.status.success() {
            return None;
        }
        Some(String::from_utf8_lossy(&out.stdout).trim().to_string())
    };
    Some((which("age")?, which("age-keygen")?))
}

struct EnvFixture {
    dir: tempfile::TempDir,
    identity: String,
    age: String,
    files: HashMap<String, Vec<u8>>,
}

fn env_fixture() -> EnvFixture {
    let (age, keygen) = age_tools().expect("age v1.4.0 CLI not available; set COFFER_AGE_BIN");
    let dir = tempfile::tempdir().unwrap();
    let identity_path = dir.path().join("identity");
    let out = Command::new(&keygen)
        .arg("-o")
        .arg(&identity_path)
        .output()
        .unwrap();
    assert!(out.status.success(), "age-keygen failed");
    let identity = fs::read_to_string(&identity_path).unwrap();
    let recipient = String::from_utf8(
        Command::new(&keygen)
            .args(["-y"])
            .arg(&identity_path)
            .output()
            .unwrap()
            .stdout,
    )
    .unwrap()
    .lines()
    .next()
    .unwrap()
    .to_string();

    let mut files = HashMap::new();
    for profile in ["app", "shared", "alice-smith"] {
        let meta = serde_json::json!({
            "schema_version": 1,
            "profile": profile,
            "template": {"id": "custom", "version": 1, "fields": ["SECRET", "SUFFIX"]},
            "version": 1
        });
        files.insert(format!("{profile}.meta"), meta.to_string().into_bytes());
        for field in ["SECRET", "SUFFIX"] {
            let envelope = serde_json::json!({
                "profile": profile,
                "field": field,
                "value": format!("{profile}-{field}-value"),
                "version": 1,
                "updated_at": "2026-12-24T00:00:00Z"
            })
            .to_string();
            let mut child = Command::new(&age)
                .args(["--encrypt", "-r", &recipient])
                .stdin(Stdio::piped())
                .stdout(Stdio::piped())
                .spawn()
                .unwrap();
            child
                .stdin
                .as_mut()
                .unwrap()
                .write_all(envelope.as_bytes())
                .unwrap();
            let cipher = child.wait_with_output().unwrap().stdout;
            files.insert(format!("{profile}.{field}.coffer"), cipher);
        }
    }
    EnvFixture {
        dir,
        identity,
        age,
        files,
    }
}

struct MapFetcher(HashMap<String, Vec<u8>>);

impl Fetcher for MapFetcher {
    fn fetch(&self, path: &str) -> Result<Vec<u8>, coffer_sdk::CofferError> {
        self.0
            .get(path)
            .cloned()
            .ok_or_else(|| coffer_sdk::CofferError(format!("no fixture file {path}")))
    }
}

fn expander(fx: &EnvFixture) -> EnvExpander {
    let opts = Options {
        identity: Some(fx.identity.clone()),
        age_bin: Some(fx.age.clone()),
        ..Options::default()
    };
    EnvExpander::new(fx.dir.path(), opts)
        .with_fetcher(std::sync::Arc::new(MapFetcher(fx.files.clone())))
}

fn write_config(fx: &EnvFixture) {
    fs::write(
        fx.dir.path().join("coffer.yaml"),
        format!("profile: app\nrepo: o/r\ncommit: {}\n", "9".repeat(40)),
    )
    .unwrap();
}

#[test]
fn expand_pinned_and_cross_profile() {
    let fx = env_fixture();
    write_config(&fx);
    let mut e = expander(&fx);
    let out = e
        .expand("pre-${coffer:SECRET}-mid-${coffer:shared.SUFFIX}-post")
        .unwrap();
    assert_eq!(out, "pre-app-SECRET-value-mid-shared-SUFFIX-value-post");
    // Foreign ${...} forms pass through untouched.
    assert_eq!(e.expand("${HOME}/x").unwrap(), "${HOME}/x");
}

#[test]
fn resolve_env_file_mixed() {
    let fx = env_fixture();
    write_config(&fx);
    let env_path = fx.dir.path().join("test.env");
    fs::write(
        &env_path,
        "# comment\n\nPLAIN=as-is\nMIX=${coffer:SECRET}-${coffer:shared.SUFFIX}\nCROSS=${coffer:shared.SECRET}\n",
    )
    .unwrap();
    let kv = expander(&fx).resolve_env_file(&env_path).unwrap();
    assert_eq!(kv.len(), 3);
    assert_eq!(kv["PLAIN"], "as-is");
    assert_eq!(kv["MIX"], "app-SECRET-value-shared-SUFFIX-value");
    assert_eq!(kv["CROSS"], "shared-SECRET-value");
}

#[test]
fn expand_user_variable() {
    let fx = env_fixture();
    write_config(&fx);
    let prev = std::env::var("COFFER_USER").ok();
    std::env::set_var("COFFER_USER", "Alice_Smith");
    let mut e = expander(&fx);
    let out = e.expand("${coffer:@USER.SECRET}").unwrap();
    assert_eq!(out, "alice-smith-SECRET-value");
    assert!(e.expand("${coffer:@FOO.SECRET}").is_err());
    assert!(e.expand("${coffer:app.@USER}").is_err());
    match prev {
        Some(v) => std::env::set_var("COFFER_USER", v),
        None => std::env::remove_var("COFFER_USER"),
    }
}

#[test]
fn missing_field_is_loud() {
    let fx = env_fixture();
    write_config(&fx);
    let env_path = fx.dir.path().join("bad.env");
    fs::write(&env_path, "X=${coffer:NOPE}\n").unwrap();
    let err = expander(&fx).resolve_env_file(&env_path).unwrap_err();
    assert!(err.to_string().contains("NOPE"), "err = {err}");
}
