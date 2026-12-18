"""Coffer consumer SDK for Python.

Fetches ciphertext from a pinned commit, decrypts in memory with the age CLI
v1.4.0+ (PQ hybrid stanza support), validates envelopes, returns values.
Nothing is written to disk except a temporary identity file when the caller
supplies identity content instead of a path.
"""

from __future__ import annotations

import base64
import json
import os
import re
import shutil
import subprocess
import tempfile
import urllib.error
import urllib.request
from dataclasses import dataclass, field
from pathlib import Path
from typing import Callable, Mapping

FIELDS = ("mode", "baseUrl", "api-key", "model")


class CofferError(Exception):
    """Raised for any validation, fetch or decryption failure. Fail loud."""


@dataclass
class Result:
    profile: str
    template: str
    values: dict[str, str] = field(default_factory=dict)
    versions: dict[str, int] = field(default_factory=dict)

    def get(self, name: str) -> str | None:
        return self.values.get(name)


Fetcher = Callable[[str], bytes]


def load(
    config_path: str | os.PathLike[str] | None = None,
    *,
    profile: str | None = None,
    repo: str | None = None,
    commit: str | None = None,
    identity: str | None = None,
    token: str | None = None,
    api_base: str | None = None,
    fetcher: Fetcher | None = None,
    min_versions: Mapping[str, int] | None = None,
    age_bin: str | None = None,
) -> Result:
    """Load one profile and decrypt all fields into memory."""
    cfg = _resolve_config(config_path, profile, repo, commit)
    identity_ref = _resolve_identity(identity)
    fetch = fetcher or _github_fetcher(cfg, token, api_base)
    age = _resolve_age_bin(age_bin)
    if not age:
        raise CofferError("age CLI v1.4.0+ not found; set COFFER_AGE_BIN")

    meta = _parse_meta(json.loads(fetch(cfg["profile"] + ".meta").decode("utf-8")), cfg["profile"])
    result = Result(profile=cfg["profile"], template=meta["template"]["id"])
    for name in FIELDS:
        cipher = fetch(f"{cfg['profile']}.{name}.coffer")
        plain = _decrypt(age, identity_ref, cipher)
        env = _parse_envelope(json.loads(plain.decode("utf-8")), cfg["profile"], name)
        if env["version"] < 1:
            raise CofferError(f"{name}: invalid version {env['version']}")
        floor = (min_versions or {}).get(name)
        if floor is not None and env["version"] < floor:
            raise CofferError(f"{name}: version {env['version']} below floor {floor}")
        result.values[name] = env["value"]
        result.versions[name] = env["version"]
    return result


def apply_env(result: Result, mapping: Mapping[str, str]) -> None:
    """Copy selected fields into process environment variables."""
    for field_name, env_name in mapping.items():
        if field_name in result.values:
            os.environ[env_name] = result.values[field_name]


def _resolve_config(config_path, profile, repo, commit) -> dict[str, str]:
    if config_path is not None or (profile is None and repo is None and commit is None):
        text = Path(config_path or "coffer.yaml").read_text(encoding="utf-8")
        cfg = _parse_project_config(text)
    else:
        cfg = {"profile": profile or "", "repo": repo or "", "commit": commit or ""}
    if not cfg["profile"] or not cfg["commit"]:
        raise CofferError("profile and commit are required")
    parts = cfg["repo"].split("/")
    if len(parts) != 2 or not parts[0] or not parts[1]:
        raise CofferError(f"invalid repo {cfg['repo']!r}: want owner/repo")
    if not re.fullmatch(r"[0-9a-f]{40}", cfg["commit"]):
        raise CofferError(f"invalid commit {cfg['commit']!r}: want 40 hex chars")
    return cfg


def _parse_project_config(text: str) -> dict[str, str]:
    out: dict[str, str] = {}
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if ":" not in line:
            raise CofferError(f"invalid config line: {raw}")
        k, v = line.split(":", 1)
        out[k.strip()] = v.strip().strip("\"'")
    return {"profile": out.get("profile", ""), "repo": out.get("repo", ""), "commit": out.get("commit", "")}


def _resolve_identity(explicit: str | None) -> dict[str, str | None]:
    """Return {'path': ..., 'content': ...}. Content is written to a temp file for the CLI."""
    ref = explicit or os.environ.get("COFFER_IDENTITY") or ""
    # age-keygen files have comment lines before the key, so content may not
    # start with AGE-SECRET-KEY-. A path never contains a newline.
    if "AGE-SECRET-KEY-" in ref and ("\n" in ref or ref.startswith("AGE-SECRET-KEY-")):
        return {"path": None, "content": ref}
    if ref:
        return {"path": ref, "content": None}
    return {
        "path": str(Path.home() / ".config" / "coffer" / "identity"),
        "content": None,
    }


def _resolve_age_bin(explicit: str | None) -> str | None:
    if explicit:
        return explicit
    env = os.environ.get("COFFER_AGE_BIN")
    if env:
        return os.path.join(env, "age") if os.path.isdir(env) else env
    return shutil.which("age")


def _decrypt(age: str, identity_ref: dict[str, str | None], cipher: bytes) -> bytes:
    tmp = None
    try:
        if identity_ref["content"] is not None:
            fd, tmp = tempfile.mkstemp(prefix="coffer-identity-")
            os.fchmod(fd, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as f:
                f.write(identity_ref["content"] + "\n")
            path = tmp
        else:
            path = identity_ref["path"]
        proc = subprocess.run(
            [age, "--decrypt", "-i", path],
            input=cipher,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            check=False,
        )
        if proc.returncode != 0:
            raise CofferError("decrypt failed: " + proc.stderr.decode("utf-8", "replace").strip())
        return proc.stdout
    except FileNotFoundError as exc:
        raise CofferError(f"age CLI not found: {age}") from exc
    finally:
        if tmp is not None:
            try:
                os.unlink(tmp)
            except OSError:
                pass


def _parse_meta(m: dict, profile: str) -> dict:
    if m.get("profile") != profile:
        raise CofferError(f"meta profile mismatch: got {m.get('profile')}, want {profile}")
    tpl = m.get("template") or {}
    if tpl.get("id") != "llm" or tpl.get("version") != 1:
        raise CofferError(f"unsupported template {tpl.get('id')} v{tpl.get('version')}")
    if tuple(tpl.get("fields") or ()) != FIELDS:
        raise CofferError("meta fields do not match llm v1")
    return m


def _parse_envelope(e: dict, profile: str, field_name: str) -> dict:
    if e.get("profile") != profile or e.get("field") != field_name:
        raise CofferError(
            f"envelope mismatch: got {e.get('profile')}/{e.get('field')}, want {profile}/{field_name}"
        )
    return e


def _github_fetcher(cfg: dict[str, str], token: str | None, api_base: str | None) -> Fetcher:
    base = api_base or os.environ.get("COFFER_API_BASE") or "https://api.github.com"
    tok = token or os.environ.get("COFFER_TOKEN") or os.environ.get("GITHUB_TOKEN") or ""
    headers = {"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2026-03-10"}
    if tok:
        headers["Authorization"] = "Bearer " + tok

    def get_json(url: str) -> dict:
        req = urllib.request.Request(url, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=30) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            raise CofferError(f"GitHub API {exc.code} for {url}") from exc
        except urllib.error.URLError as exc:
            raise CofferError(f"network error for {url}: {exc.reason}") from exc

    def fetch(path: str) -> bytes:
        root = f"{base}/repos/{cfg['repo']}"
        file = get_json(f"{root}/contents/{path}?ref={cfg['commit']}")
        sha = file.get("sha", "")
        if not re.fullmatch(r"[0-9a-f]{40}", sha):
            raise CofferError(f"invalid blob sha {sha!r}")
        blob = get_json(f"{root}/git/blobs/{sha}")
        if blob.get("encoding") != "base64":
            raise CofferError(f"unexpected blob encoding {blob.get('encoding')!r}")
        return base64.b64decode(str(blob.get("content", "")).replace("\n", ""))

    return fetch
