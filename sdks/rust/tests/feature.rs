//! Feature-level tests for ref selection, branch fetching, and @USER expressions.

use std::collections::HashMap;
use std::fs;
use std::io::{Read, Write};
use std::net::TcpListener;
use std::path::PathBuf;
use std::process::{Command, Stdio};
use std::thread;

use coffer_sdk::{parse_project_config, resolve_config, Config, EnvExpander, Fetcher, Options};

fn age_tools() -> Option<(String, String)> {
    let d = std::env::var("COFFER_AGE_BIN").ok()?;
    let age = format!("{d}/age");
    let keygen = format!("{d}/age-keygen");
    if fs::metadata(&age).is_ok() && fs::metadata(&keygen).is_ok() {
        Some((age, keygen))
    } else {
        None
    }
}

fn fixture(profiles: &[&str]) -> (tempfile::TempDir, String, HashMap<String, Vec<u8>>) {
    let (age, keygen) = age_tools().expect("age v1.4.0 CLI not available; set COFFER_AGE_BIN");
    let dir = tempfile::tempdir().unwrap();
    let identity_path = dir.path().join("identity");
    let out = Command::new(&keygen).arg("-o").arg(&identity_path).output().unwrap();
    assert!(out.status.success(), "age-keygen failed");
    let identity = fs::read_to_string(&identity_path).unwrap();
    let recipient = String::from_utf8(
        Command::new(&keygen).args(["-y"]).arg(&identity_path).output().unwrap().stdout,
    )
    .unwrap()
    .lines()
    .next()
    .unwrap()
    .to_string();

    let mut files = HashMap::new();
    for profile in profiles {
        let meta = serde_json::json!({
            "schema_version": 1,
            "profile": profile,
            "template": {"id": "custom", "version": 1, "fields": ["SECRET", "SUFFIX"]},
            "version": 1
        });
        files.insert(format!("{profile}.meta"), meta.to_string().into_bytes());
        for field in ["SECRET", "SUFFIX"] {
            let env = serde_json::json!({
                "profile": profile,
                "field": field,
                "value": format!("{profile}-{field}-value"),
                "version": 1
            });
            let mut child = Command::new(&age)
                .args(["-r", &recipient])
                .stdin(Stdio::piped())
                .stdout(Stdio::piped())
                .spawn()
                .unwrap();
            child.stdin.take().unwrap().write_all(env.to_string().as_bytes()).unwrap();
            files.insert(format!("{profile}.{field}.coffer"), child.wait_with_output().unwrap().stdout);
        }
    }
    (dir, identity, files)
}

fn sha_for(name: &str) -> String {
    // Deterministic 40-hex blob sha from the file name.
    let mut h: u32 = 0x811c9dc5;
    for b in name.bytes() {
        h ^= b as u32;
        h = h.wrapping_mul(0x01000193);
    }
    let s = format!("{:08x}", h);
    s.repeat(5)
}

fn serve_vault(files: HashMap<String, Vec<u8>>, expected_ref: &'static str) -> (String, std::sync::Arc<std::sync::Mutex<Vec<String>>>) {
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let refs = std::sync::Arc::new(std::sync::Mutex::new(Vec::new()));
    let refs2 = refs.clone();
    let sha_to_bytes: HashMap<String, Vec<u8>> = files
        .iter()
        .map(|(name, bytes)| (sha_for(name), bytes.clone()))
        .collect();

    thread::spawn(move || {
        for stream in listener.incoming() {
            let Ok(mut stream) = stream else { continue };
            let mut buf = [0u8; 4096];
            let n = stream.read(&mut buf).unwrap_or(0);
            let req = String::from_utf8_lossy(&buf[..n]).to_string();
            let first_line = req.lines().next().unwrap_or("").to_string();
            let uri = first_line.split_whitespace().nth(1).unwrap_or("");
            let (path, query) = uri.split_once('?').unwrap_or((uri, ""));
            let ref_param = query
                .split('&')
                .find_map(|kv| kv.strip_prefix("ref="))
                .map(|v| v.replace("%2F", "/").replace("%2f", "/"))
                .unwrap_or_default();
            let (status, body) = if path.starts_with("/repos/o/r/git/blobs/") {
                let sha = path.rsplit('/').next().unwrap_or("");
                match sha_to_bytes.get(sha) {
                    Some(b) => (
                        "200 OK",
                        serde_json::json!({"encoding": "base64", "content": base64::Engine::encode(&base64::engine::general_purpose::STANDARD, b)}).to_string(),
                    ),
                    None => ("404 Not Found", String::new()),
                }
            } else if path.starts_with("/repos/o/r/contents/") {
                refs2.lock().unwrap().push(ref_param.clone());
                let name = path.split("/contents/").nth(1).unwrap_or("");
                if ref_param == expected_ref && files.contains_key(name) {
                    ("200 OK", serde_json::json!({"sha": sha_for(name)}).to_string())
                } else {
                    ("404 Not Found", String::new())
                }
            } else {
                ("404 Not Found", String::new())
            };
            let resp = format!(
                "HTTP/1.1 {status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = stream.write_all(resp.as_bytes());
        }
    });
    (format!("http://127.0.0.1:{port}"), refs)
}

#[test]
fn config_ref_table_and_validation() {
    let commit = "a".repeat(40);
    let cases = [
        (format!("profile: demo\nrepo: o/r\ncommit: {commit}\n"), commit.as_str()),
        ("profile: demo\nrepo: o/r\nbranch: users/alice\n".to_string(), "users/alice"),
        (format!("profile: demo\nrepo: o/r\ncommit: {commit}\nbranch: users/alice\n"), commit.as_str()),
        ("profile: demo\nrepo: o/r\n".to_string(), "main"),
    ];
    for (text, want) in cases {
        let cfg = parse_project_config(&text).unwrap();
        assert_eq!(cfg.reference(), want);
    }

    for bad in [
        Options { profile: Some("demo".into()), repo: Some("o/r".into()), commit: Some("abc".into()), ..Default::default() },
        Options { profile: Some("demo".into()), repo: Some("o/r".into()), commit: Some("z".repeat(40)), ..Default::default() },
        Options { profile: Some("demo".into()), repo: Some("o/r".into()), branch: Some("bad..branch".into()), ..Default::default() },
        Options { profile: Some("demo".into()), repo: Some("o/r".into()), branch: Some("users/".into()), ..Default::default() },
        Options { profile: Some("demo".into()), repo: Some("o/r".into()), branch: Some("x.lock".into()), ..Default::default() },
        Options { profile: Some("".into()), repo: Some("o/r".into()), commit: Some(commit.clone()), ..Default::default() },
        Options { profile: Some("demo".into()), repo: Some("bad".into()), commit: Some(commit.clone()), ..Default::default() },
    ] {
        assert!(resolve_config(&bad).is_err(), "expected config error");
    }
    let branch = resolve_config(&Options {
        profile: Some("demo".into()), repo: Some("o/r".into()), branch: Some("users/alice".into()), ..Default::default()
    }).unwrap();
    assert_eq!(branch.reference(), "users/alice");
}

#[test]
fn github_fetcher_escapes_branch_ref() {
    let (dir, _identity, files) = fixture(&["app"]);
    let (base, refs) = serve_vault(files.clone(), "users/alice");
    let cfg = Config {
        profile: "app".into(), repo: "o/r".into(), commit: String::new(), branch: "users/alice".into(),
    };
    let opts = Options { api_base: Some(base), token: Some("t".into()), ..Default::default() };
    let f = coffer_sdk::GitHubFetcher::new(&cfg, &opts);
    assert_eq!(f.fetch("app.meta").unwrap(), files["app.meta"]);
    assert_eq!(*refs.lock().unwrap(), vec!["users/alice".to_string()]);
    drop(dir);
}

struct MapFetcher(HashMap<String, Vec<u8>>);
impl Fetcher for MapFetcher {
    fn fetch(&self, path: &str) -> Result<Vec<u8>, coffer_sdk::CofferError> {
        self.0.get(path).cloned().ok_or_else(|| coffer_sdk::CofferError(format!("missing {path}")))
    }
}

#[test]
fn cross_profile_expansion_uses_branch_ref() {
    let (dir, identity, files) = fixture(&["app", "shared"]);
    let (base, refs) = serve_vault(files, "users/alice");
    fs::write(dir.path().join("coffer.yaml"), "profile: app\nrepo: o/r\nbranch: users/alice\n").unwrap();
    let opts = Options {
        identity: Some(identity), token: Some("t".into()), api_base: Some(base), ..Default::default()
    };
    let mut e = EnvExpander::new(dir.path(), opts);
    let out = e.expand("${coffer:SECRET}-${coffer:shared.SUFFIX}").unwrap();
    assert_eq!(out, "app-SECRET-value-shared-SUFFIX-value");
    let seen = refs.lock().unwrap();
    assert_eq!(seen.len(), 6);
    assert!(seen.iter().all(|r| r == "users/alice"));
}

#[test]
fn user_variable_precedence_normalization_and_failures() {
    let (dir, identity, files) = fixture(&["app", "shared", "alice-smith", "deepseek-alice-smith"]);
    fs::write(dir.path().join("coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n").unwrap();
    let home = tempfile::tempdir().unwrap();
    let prev_home = std::env::var("HOME").ok();
    let prev_user = std::env::var("COFFER_USER").ok();
    std::env::set_var("HOME", home.path());
    std::env::remove_var("COFFER_USER");
    fs::create_dir_all(home.path().join(".config/coffer")).unwrap();
    fs::write(home.path().join(".config/coffer/config.yaml"), "user: Alice.Smith\n").unwrap();

    let mut opts = Options { identity: Some(identity.clone()), ..Default::default() };
    opts.min_versions.clear();
    let mut e = EnvExpander::new(dir.path(), opts.clone())
        .with_fetcher(std::sync::Arc::new(MapFetcher(files.clone())));

    assert_eq!(e.expand("${coffer:@USER.SECRET}").unwrap(), "alice-smith-SECRET-value");

    std::env::set_var("COFFER_USER", "Alice_Smith");
    let mut e2 = EnvExpander::new(dir.path(), opts.clone())
        .with_fetcher(std::sync::Arc::new(MapFetcher(files.clone())));
    assert_eq!(e2.expand("${coffer:deepseek-@USER.SECRET}").unwrap(), "deepseek-alice-smith-SECRET-value");

    let foreign = "${HOME}/x $HOME ${coffer:${USER}}";
    assert_eq!(e2.expand(foreign).unwrap(), foreign);

    std::env::set_var("COFFER_USER", "...");
    let mut e3 = EnvExpander::new(dir.path(), opts.clone())
        .with_fetcher(std::sync::Arc::new(MapFetcher(files.clone())));
    assert!(e3.expand("${coffer:@USER.SECRET}").is_err());

    std::env::set_var("COFFER_USER", "alice-smith");
    let mut e4 = EnvExpander::new(dir.path(), opts)
        .with_fetcher(std::sync::Arc::new(MapFetcher(files.clone())));
    assert!(e4.expand("${coffer:@TEAM.SECRET}").is_err());

    std::env::set_var("COFFER_USER", "Alice_Smith");
    let env_path: PathBuf = dir.path().join("mixed.env");
    fs::write(&env_path, "PLAIN=as-is\nUSER_KEY=${coffer:@USER.SECRET}\nFOREIGN=${HOME}/x\n").unwrap();
    let mut e5 = EnvExpander::new(dir.path(), Options { identity: Some(identity), ..Default::default() })
        .with_fetcher(std::sync::Arc::new(MapFetcher(files)));
    let kv = e5.resolve_env_file(&env_path).unwrap();
    assert_eq!(kv["PLAIN"], "as-is");
    assert_eq!(kv["USER_KEY"], "alice-smith-SECRET-value");
    assert_eq!(kv["FOREIGN"], "${HOME}/x");

    match prev_home { Some(v) => std::env::set_var("HOME", v), None => std::env::remove_var("HOME") }
    match prev_user { Some(v) => std::env::set_var("COFFER_USER", v), None => std::env::remove_var("COFFER_USER") }
}

fn encrypt_envelope(dir: &std::path::Path, profile: &str, field: &str, value: &str) -> Vec<u8> {
    let (age, keygen) = age_tools().unwrap();
    let recipient = String::from_utf8(
        Command::new(&keygen).args(["-y"]).arg(dir.join("identity")).output().unwrap().stdout,
    )
    .unwrap()
    .lines()
    .next()
    .unwrap()
    .to_string();
    let env = serde_json::json!({"profile": profile, "field": field, "value": value, "version": 1});
    let mut child = Command::new(&age)
        .args(["-r", &recipient])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    child.stdin.take().unwrap().write_all(env.to_string().as_bytes()).unwrap();
    child.wait_with_output().unwrap().stdout
}

#[test]
fn expression_boundary_forms_and_one_pass() {
    let (dir, identity, mut files) = fixture(&["app", "shared"]);
    fs::write(dir.path().join("coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n").unwrap();
    let prev = std::env::var("COFFER_USER").ok();
    std::env::set_var("COFFER_USER", "alice-smith");

    let mut opts = Options { identity: Some(identity.clone()), ..Default::default() };
    opts.min_versions.clear();
    let mut e = EnvExpander::new(dir.path(), opts.clone())
        .with_fetcher(std::sync::Arc::new(MapFetcher(files.clone())));

    for literal in [
        "${coffer:}", "${coffer:", "${coffer:${USER}.SECRET}", "${coffer:app/@USER.SECRET}",
        "$HOME", "${HOME}/x",
    ] {
        assert_eq!(e.expand(literal).unwrap(), literal);
    }
    for bad in [
        "${coffer:.SECRET}", "${coffer:app.}", "${coffer:app..SECRET}",
        "${coffer:app.SECRET.extra}", "${coffer:@USER}", "${coffer:@USER1.SECRET}",
        "${coffer:@user.SECRET}",
    ] {
        assert!(e.expand(bad).is_err(), "expected error for {bad}");
    }
    assert_eq!(e.expand("${coffer:SECRET}|${coffer:SECRET}").unwrap(), "app-SECRET-value|app-SECRET-value");

    // One-pass expansion: decrypted values containing ${...} are not re-expanded.
    let mut meta: serde_json::Value = serde_json::from_slice(&files["app.meta"]).unwrap();
    meta["template"]["fields"].as_array_mut().unwrap().push(serde_json::json!("INJECT"));
    files.insert("app.meta".to_string(), meta.to_string().into_bytes());
    files.insert("app.INJECT.coffer".to_string(), encrypt_envelope(dir.path(), "app", "INJECT", "${coffer:SECRET}-${HOME}"));
    let mut e2 = EnvExpander::new(dir.path(), Options { identity: Some(identity), ..Default::default() })
        .with_fetcher(std::sync::Arc::new(MapFetcher(files)));
    assert_eq!(e2.expand("${coffer:INJECT}").unwrap(), "${coffer:SECRET}-${HOME}");

    match prev { Some(v) => std::env::set_var("COFFER_USER", v), None => std::env::remove_var("COFFER_USER") }
}

#[test]
fn fetcher_rejects_invalid_sha_encoding_and_status() {
    let cases = [
        ("bad sha", "HTTP/1.1 200 OK", r#"{"sha":"short"}"#, ""),
        ("bad encoding", "HTTP/1.1 200 OK", r#"{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}"#, r#"{"encoding":"utf8"}"#),
        ("404", "HTTP/1.1 404 Not Found", "", ""),
        ("500", "HTTP/1.1 500 Internal Server Error", "", ""),
    ];
    for (name, status, contents, blob) in cases {
        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let port = listener.local_addr().unwrap().port();
        let contents = contents.to_string();
        let blob = blob.to_string();
        let status = status.to_string();
        thread::spawn(move || {
            for stream in listener.incoming() {
                let Ok(mut stream) = stream else { continue };
                let mut buf = [0u8; 4096];
                let n = stream.read(&mut buf).unwrap_or(0);
                let req = String::from_utf8_lossy(&buf[..n]).to_string();
                let uri = req.lines().next().unwrap_or("").split_whitespace().nth(1).unwrap_or("");
                let body = if uri.contains("/contents/") { &contents } else { &blob };
                let resp = format!(
                    "{status}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                    body.len()
                );
                let _ = stream.write_all(resp.as_bytes());
            }
        });
        let cfg = Config {
            profile: "app".into(), repo: "o/r".into(), commit: String::new(), branch: "main".into(),
        };
        let opts = Options { api_base: Some(format!("http://127.0.0.1:{port}")), token: Some("t".into()), ..Default::default() };
        let f = coffer_sdk::GitHubFetcher::new(&cfg, &opts);
        assert!(f.fetch("app.meta").is_err(), "expected error for {name}");
    }
}

#[test]
fn min_versions_floor_on_branch() {
    let (_dir, identity, files) = fixture(&["app"]);
    let cfg = Config {
        profile: "app".into(), repo: "o/r".into(), commit: String::new(), branch: "users/alice".into(),
    };
    let f = MapFetcher(files);
    let mut base = Options { identity: Some(identity), ..Default::default() };
    base.min_versions.clear();
    assert!(coffer_sdk::load_with(&base, &cfg, &f).is_ok());
    base.min_versions.insert("SECRET".into(), 1);
    assert!(coffer_sdk::load_with(&base, &cfg, &f).is_ok());
    base.min_versions.insert("SECRET".into(), 2);
    assert!(coffer_sdk::load_with(&base, &cfg, &f).is_err());
}
