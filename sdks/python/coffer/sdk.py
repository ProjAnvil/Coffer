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
import urllib.parse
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
    branch: str | None = None,
    identity: str | None = None,
    token: str | None = None,
    api_base: str | None = None,
    fetcher: Fetcher | None = None,
    min_versions: Mapping[str, int] | None = None,
) -> Result:
    """Load one profile and decrypt all fields into memory."""
    cfg = _resolve_config(config_path, profile, repo, commit, branch)
    identity_ref = _resolve_identity(identity)
    fetch = fetcher or _github_fetcher(cfg, token, api_base)

    meta = _parse_meta(json.loads(fetch(cfg["profile"] + ".meta").decode("utf-8")), cfg["profile"])
    result = Result(profile=cfg["profile"], template=meta["template"]["id"])
    for name in meta["template"]["fields"]:
        cipher = fetch(f"{cfg['profile']}.{name}.coffer")
        plain = _decrypt(identity_ref, cipher)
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


def _config_ref(cfg: dict[str, str]) -> str:
    return cfg.get("commit") or cfg.get("branch") or "main"


def _validate_branch(branch: str) -> None:
    bad = (
        not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._/-]{0,199}", branch)
        or ".." in branch
        or "//" in branch
        or "@{" in branch
        or branch.endswith(("/", ".lock", "."))
    )
    if bad:
        raise CofferError(f"invalid branch {branch!r}")


def _resolve_config(config_path, profile, repo, commit, branch=None) -> dict[str, str]:
    if config_path is not None or (
        profile is None and repo is None and commit is None and branch is None
    ):
        text = Path(config_path or "coffer.yaml").read_text(encoding="utf-8")
        cfg = _parse_project_config(text)
    else:
        cfg = {
            "profile": profile or "",
            "repo": repo or "",
            "commit": commit or "",
            "branch": branch or "",
        }
    if not cfg["profile"]:
        raise CofferError("profile is required")
    parts = cfg["repo"].split("/")
    if len(parts) != 2 or not parts[0] or not parts[1]:
        raise CofferError(f"invalid repo {cfg['repo']!r}: want owner/repo")
    if cfg.get("commit"):
        if not re.fullmatch(r"[0-9a-f]{40}", cfg["commit"]):
            raise CofferError(f"invalid commit {cfg['commit']!r}: want 40 hex chars")
    elif cfg.get("branch"):
        _validate_branch(cfg["branch"])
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
    return {
        "profile": out.get("profile", ""),
        "repo": out.get("repo", ""),
        "commit": out.get("commit", ""),
        "branch": out.get("branch", ""),
    }


def _resolve_identity(explicit: str | None) -> str:
    """Return the identity CONTENT (the AGE-SECRET-KEY-... text).

    Accepts the key text itself, COFFER_IDENTITY holding either, or the
    default ~/.config/coffer/identity file. Decryption is native, so the
    content never touches disk on our side.
    """
    ref = explicit or os.environ.get("COFFER_IDENTITY") or ""
    # age-keygen files have comment lines before the key, so content may not
    # start with AGE-SECRET-KEY-. A path never contains a newline.
    if "AGE-SECRET-KEY-" in ref and ("\n" in ref or ref.startswith("AGE-SECRET-KEY-")):
        return ref
    if ref:
        with open(ref, encoding="utf-8") as f:
            return f.read()
    with open(Path.home() / ".config" / "coffer" / "identity", encoding="utf-8") as f:
        return f.read()


def _decrypt(identity_content: str, cipher: bytes) -> bytes:
    # Native in-memory age decryption (hybrid mlkem768x25519 + X25519
    # stanzas): no age CLI, no subprocess, nothing written to disk.
    from .agedecrypt import decrypt, AgeError

    try:
        return decrypt(identity_content, cipher)
    except AgeError as exc:
        raise CofferError(str(exc)) from exc


def _parse_meta(m: dict, profile: str) -> dict:
    if m.get("profile") != profile:
        raise CofferError(f"meta profile mismatch: got {m.get('profile')}, want {profile}")
    tpl = m.get("template") or {}
    # The pinned llm v1 template keeps its compile-time field list; any
    # other id reads its fields from the commit-pinned meta itself
    # (free-form --fields profiles). The pin defines the surface either way.
    if tpl.get("id") == "llm":
        if tuple(tpl.get("fields") or ()) != FIELDS:
            raise CofferError("meta fields do not match llm v1")
    elif not tpl.get("fields"):
        raise CofferError("meta carries no field list")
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
        ref = urllib.parse.quote(_config_ref(cfg), safe="")
        file = get_json(f"{root}/contents/{path}?ref={ref}")
        sha = file.get("sha", "")
        if not re.fullmatch(r"[0-9a-f]{40}", sha):
            raise CofferError(f"invalid blob sha {sha!r}")
        blob = get_json(f"{root}/git/blobs/{sha}")
        if blob.get("encoding") != "base64":
            raise CofferError(f"unexpected blob encoding {blob.get('encoding')!r}")
        return base64.b64decode(str(blob.get("content", "")).replace("\n", ""))

    return fetch


# ---------------------------------------------------------------------------
# ${coffer:<key>} expression expansion over env files
# ---------------------------------------------------------------------------

_EXPR = re.compile(r"\$\{coffer:([A-Za-z0-9_@.-]+)\}")
_VAR = re.compile(r"@([A-Za-z][A-Za-z0-9_]*)")
_KEY = re.compile(r"[A-Za-z0-9_.-]+")
_PROFILE = re.compile(r"[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?")
_FIELD = re.compile(r"[A-Za-z][A-Za-z0-9_-]*")


def _resolve_user() -> str:
    """Resolve @USER from COFFER_USER, local config, or the OS user name."""
    raw = os.environ.get("COFFER_USER", "").strip()
    if not raw:
        try:
            text = (Path.home() / ".config" / "coffer" / "config.yaml").read_text(encoding="utf-8")
            for line in text.splitlines():
                m = re.match(r"user:\s*(\S+)\s*$", line.strip())
                if m:
                    raw = m.group(1).strip("\"'")
                    break
        except OSError:
            pass
    if not raw:
        raw = os.environ.get("LOGNAME") or os.environ.get("USER") or os.environ.get("USERNAME") or ""
        if not raw:
            import getpass
            raw = getpass.getuser()
    if not raw.isascii():
        raise CofferError(f"cannot resolve user {raw!r}: non-ASCII")
    u = re.sub(r"[^a-z0-9]+", "-", raw.strip().lower()).strip("-")
    if not _PROFILE.fullmatch(u):
        raise CofferError(f"cannot resolve user {raw!r}: set COFFER_USER")
    return u


def _expand_key_vars(key: str) -> str:
    user = ""
    unknown: list[str] = []

    def sub(m: "re.Match[str]") -> str:
        nonlocal user
        if m.group(1) != "USER":
            unknown.append(m.group(0))
            return m.group(0)
        if not user:
            user = _resolve_user()
        return user

    out = _VAR.sub(sub, key)
    if unknown:
        raise CofferError(f"unknown variable {unknown[0]!r}")
    if not _KEY.fullmatch(out):
        raise CofferError(f"invalid key {key!r}")
    return out


class EnvExpander:
    """Resolves ``${coffer:<key>}`` expressions in env-file values.

    Keys: ``<field>`` reads the profile pinned by the coffer.yaml beside
    the env file; ``<profile>.<field>`` reads another profile at the same
    pinned commit (a commit is a whole-vault snapshot). Profiles load once
    and are cached; plaintext stays in memory.
    """

    def __init__(self, project_dir, **load_kwargs):
        self._dir = str(project_dir)
        self._config_path = os.path.join(self._dir, "coffer.yaml")
        self._load_kwargs = load_kwargs
        self._pinned: dict[str, str] | None = None
        self._loaded: dict[str, Result] = {}

    def expand(self, text: str) -> str:
        def sub(m: "re.Match[str]") -> str:
            return self._lookup(m.group(1))

        return _EXPR.sub(sub, text)

    def resolve_env_file(self, path) -> dict[str, str]:
        out: dict[str, str] = {}
        with open(path, "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                key, _, value = line.partition("=")
                out[key.strip()] = self.expand(value.strip())
        return out

    def _pinned_cfg(self) -> dict[str, str]:
        if self._pinned is None:
            self._pinned = _resolve_config(self._config_path, None, None, None)
        return self._pinned

    def _lookup(self, key: str) -> str:
        key = _expand_key_vars(key)
        profile, _, field = key.partition(".")
        if not field:
            profile, field = self._pinned_cfg()["profile"], profile
        if not _PROFILE.fullmatch(profile) or not _FIELD.fullmatch(field):
            raise CofferError(f"invalid key {key!r}")
        if profile not in self._loaded:
            if profile == self._pinned_cfg()["profile"]:
                self._loaded[profile] = load(self._config_path, **self._load_kwargs)
            else:
                cfg = self._pinned_cfg()
                self._loaded[profile] = load(
                    profile=profile,
                    repo=cfg["repo"],
                    commit=cfg.get("commit") or None,
                    branch=cfg.get("branch") or None,
                    **self._load_kwargs,
                )
        value = self._loaded[profile].get(field)
        if value is None:
            raise CofferError(f"profile {profile!r} has no field {field!r}")
        return value
