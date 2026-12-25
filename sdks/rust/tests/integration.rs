use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::{Read, Write};
use std::net::TcpListener;
use std::process::{Command, Stdio};
use std::thread;

use coffer_sdk::{load, load_with, resolve_config, CofferError, Config, Fetcher, Options, FIELDS};

const TEST_COMMIT: &str = "9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3";

fn values() -> HashMap<String, String> {
    HashMap::from([
        ("mode".to_string(), "openai".to_string()),
        (
            "baseUrl".to_string(),
            "https://api.deepseek.com/v1".to_string(),
        ),
        (
            "api-key".to_string(),
            "sk-fixture-key-1234567890".to_string(),
        ),
        ("model".to_string(), "deepseek-v4".to_string()),
    ])
}

fn age_tools() -> Option<(String, String)> {
    if let Ok(d) = env::var("COFFER_AGE_BIN") {
        let age = format!("{d}/age");
        let keygen = format!("{d}/age-keygen");
        if fs::metadata(&age).is_ok() && fs::metadata(&keygen).is_ok() {
            return Some((age, keygen));
        }
    }
    let age = which("age")?;
    let keygen = which("age-keygen")?;
    Some((age, keygen))
}

fn which(name: &str) -> Option<String> {
    let out = Command::new("which").arg(name).output().ok()?;
    if !out.status.success() {
        return None;
    }
    Some(String::from_utf8_lossy(&out.stdout).trim().to_string())
}

struct Fixture {
    dir: tempfile::TempDir,
    identity: String,
    files: HashMap<String, Vec<u8>>,
    age: String,
}

/// Generate ciphertext with the reference age CLI, so no private key is committed.
fn fixture() -> Fixture {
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
    let meta = serde_json::json!({
        "schema_version": 1,
        "profile": "demo",
        "template": {"id": "llm", "version": 1, "fields": FIELDS},
        "version": 1
    });
    files.insert("demo.meta".to_string(), meta.to_string().into_bytes());
    let vals = values();
    for field in FIELDS {
        let envelope = serde_json::json!({
            "profile": "demo",
            "field": field,
            "value": vals[field],
            "version": 1,
            "updated_at": "2026-12-18T00:00:00Z"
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
        let out = child.wait_with_output().unwrap();
        assert!(out.status.success());
        files.insert(format!("demo.{field}.coffer"), out.stdout);
    }
    Fixture {
        dir,
        identity,
        files,
        age,
    }
}

struct MapFetcher {
    files: HashMap<String, Vec<u8>>,
}

impl Fetcher for MapFetcher {
    fn fetch(&self, path: &str) -> Result<Vec<u8>, CofferError> {
        self.files
            .get(path)
            .cloned()
            .ok_or_else(|| CofferError(format!("missing {path}")))
    }
}

fn opts(f: &Fixture) -> Options {
    Options {
        profile: Some("demo".to_string()),
        repo: Some("o/r".to_string()),
        commit: Some(TEST_COMMIT.to_string()),
        identity: Some(f.identity.clone()),
        age_bin: Some(f.age.clone()),
        ..Default::default()
    }
}

#[test]
fn load_decrypts_in_memory() {
    let f = fixture();
    let cfg = resolve_config(&opts(&f)).unwrap();
    let res = load_with(
        &opts(&f),
        &cfg,
        &MapFetcher {
            files: f.files.clone(),
        },
    )
    .unwrap();
    assert_eq!(res.profile, "demo");
    assert_eq!(res.template, "llm");
    let vals = values();
    for field in FIELDS {
        assert_eq!(res.get(field), Some(vals[field].as_str()));
        assert_eq!(res.versions[field], 1);
    }
    res.apply_env(&[("api-key", "OPENAI_API_KEY")]);
    assert_eq!(env::var("OPENAI_API_KEY").unwrap(), vals["api-key"]);
}

#[test]
fn load_rejects_tampering() {
    let f = fixture();
    let cfg = resolve_config(&opts(&f)).unwrap();
    let base = opts(&f);

    let mut bad_commit = base.clone();
    bad_commit.commit = Some("abc".to_string());
    assert!(resolve_config(&bad_commit).is_err());

    let mut floor = base.clone();
    floor.min_versions.insert("api-key".to_string(), 2);
    assert!(load_with(
        &floor,
        &cfg,
        &MapFetcher {
            files: f.files.clone()
        }
    )
    .is_err());

    let mut corrupted = f.files.clone();
    let b = corrupted.get_mut("demo.api-key.coffer").unwrap();
    let n = b.len();
    b[n - 5] ^= 0xff;
    assert!(load_with(&base, &cfg, &MapFetcher { files: corrupted }).is_err());

    let mut swapped = f.files.clone();
    swapped.insert(
        "demo.model.coffer".to_string(),
        f.files["demo.api-key.coffer"].clone(),
    );
    assert!(load_with(&base, &cfg, &MapFetcher { files: swapped }).is_err());

    let mut injected = f.files.clone();
    injected.insert(
        "demo.meta".to_string(),
        serde_json::json!({"profile":"demo","template":{"id":"llm","version":1,
            "fields":["mode","baseUrl","api-key","evil"]}})
        .to_string()
        .into_bytes(),
    );
    assert!(load_with(&base, &cfg, &MapFetcher { files: injected }).is_err());

    let mut missing = f.files.clone();
    missing.remove("demo.model.coffer");
    assert!(load_with(&base, &cfg, &MapFetcher { files: missing }).is_err());
}

#[test]
fn load_from_config_file() {
    let f = fixture();
    let p = f.dir.path().join("coffer.yaml");
    fs::write(
        &p,
        format!("profile: demo\nrepo: o/r\ncommit: {TEST_COMMIT}\n"),
    )
    .unwrap();
    let mut o = opts(&f);
    o.config_path = Some(p);
    o.profile = None;
    o.repo = None;
    o.commit = None;
    let cfg = resolve_config(&o).unwrap();
    let res = load_with(
        &o,
        &cfg,
        &MapFetcher {
            files: f.files.clone(),
        },
    )
    .unwrap();
    assert_eq!(res.get("api-key"), Some("sk-fixture-key-1234567890"));
}

#[test]
fn load_with_branch_ref() {
    let f = fixture();
    let p = f.dir.path().join("coffer.yaml");
    fs::write(&p, "profile: demo\nrepo: o/r\nbranch: users/alice\n").unwrap();
    let mut o = opts(&f);
    o.config_path = Some(p);
    o.profile = None;
    o.repo = None;
    o.commit = None;
    let cfg = resolve_config(&o).unwrap();
    assert_eq!(cfg.reference(), "users/alice");
    let res = load_with(
        &o,
        &cfg,
        &MapFetcher {
            files: f.files.clone(),
        },
    )
    .unwrap();
    assert_eq!(res.get("api-key"), Some("sk-fixture-key-1234567890"));

    let mut bad = o.clone();
    bad.config_path = None;
    bad.profile = Some("demo".to_string());
    bad.repo = Some("o/r".to_string());
    bad.branch = Some("bad..branch".to_string());
    assert!(resolve_config(&bad).is_err());
}

/// Tiny HTTP server for the two-step fetcher test.
#[test]
fn github_fetcher_two_step_is_binary_safe() {
    let cipher = vec![0u8, 255, 254, 128, 1];
    let sha = "6abd0cbc9d4d66c1d69ece0b92b71fa3742be26a";
    let listener = TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let expected_ref = TEST_COMMIT.to_string();
    let cipher_clone = cipher.clone();
    let handle = thread::spawn(move || {
        for _ in 0..2 {
            let (mut stream, _) = listener.accept().unwrap();
            let mut buf = [0u8; 4096];
            let n = stream.read(&mut buf).unwrap();
            let req = String::from_utf8_lossy(&buf[..n]);
            let body = if req.contains("/contents/") {
                assert!(req.contains(&format!("ref={expected_ref}")));
                format!("{{\"sha\":\"{sha}\"}}")
            } else if req.contains("/git/blobs/") {
                use base64::Engine;
                let b64 = base64::engine::general_purpose::STANDARD.encode(&cipher_clone);
                format!("{{\"encoding\":\"base64\",\"content\":\"{b64}\"}}")
            } else {
                "{}".to_string()
            };
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            stream.write_all(resp.as_bytes()).unwrap();
        }
    });
    let cfg = Config {
        profile: "demo".to_string(),
        repo: "o/r".to_string(),
        commit: TEST_COMMIT.to_string(),
        branch: String::new(),
    };
    let mut o = Options::default();
    o.api_base = Some(format!("http://127.0.0.1:{port}"));
    o.token = Some("t".to_string());
    let fetcher = coffer_sdk::GitHubFetcher::new(&cfg, &o);
    assert_eq!(fetcher.fetch("demo.api-key.coffer").unwrap(), cipher);
    handle.join().unwrap();
}

#[test]
fn real_vault() {
    if env::var("COFFER_SDK_E2E").as_deref() != Ok("1") {
        return;
    }
    let commit = env::var("COFFER_SDK_COMMIT").expect("set COFFER_SDK_COMMIT");
    let (_age, _) = age_tools().unwrap();
    let mut o = Options {
        profile: Some("deepseek-v4".to_string()),
        repo: Some("ProjAnvil/coffer-vault".to_string()),
        commit: Some(commit),
        token: env::var("COFFER_TOKEN").ok(),
        ..Default::default()
    };
    o.age_bin = Some(_age);
    let res = load(&o).unwrap();
    assert_eq!(res.get("api-key"), Some("sk-demo-deepseek-key-1234567890"));
    assert_eq!(res.get("mode"), Some("openai"));
    assert_eq!(res.get("model"), Some("deepseek-chat"));
}
