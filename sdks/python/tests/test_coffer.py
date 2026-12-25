"""Tests for the Coffer Python SDK.

Offline fixtures are generated with the reference age CLI, so no private key
is committed to the repository. Set COFFER_AGE_BIN to the directory holding
`age` and `age-keygen` if they are not on PATH.
"""

import base64
import http.server
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from coffer import FIELDS, CofferError, Result, apply_env, load  # noqa: E402
from coffer.sdk import _config_ref, _github_fetcher, _parse_project_config  # noqa: E402

TEST_COMMIT = "9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3"
VALUES = {
    "mode": "openai",
    "baseUrl": "https://api.deepseek.com/v1",
    "api-key": "sk-fixture-key-1234567890",
    "model": "deepseek-v4",
}


def load_fixture():
    """Committed fixture: one hybrid identity plus encrypted fields for
    three profiles, produced by the Go reference implementation. Keeps the
    cross-implementation contract pinned without any age CLI at test time."""
    import base64
    import json
    import os

    here = os.path.dirname(__file__)
    with open(os.path.join(here, "fixtures.json"), encoding="utf-8") as f:
        raw = json.load(f)
    files = {k: base64.b64decode(v) for k, v in raw["files"].items()}
    return raw["identity"], files


def make_fixture():
    identity, files = load_fixture()
    tmp = tempfile.mkdtemp(prefix="coffer-fixture-")
    return identity, files, tmp


class CofferSDKTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.identity, cls.files, cls.tmp = make_fixture()

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def fetcher(self, files=None, calls=None):
        data = files if files is not None else self.files

        def fetch(path):
            if calls is not None:
                calls.append(path)
            if path not in data:
                raise CofferError("missing " + path)
            return data[path]

        return fetch

    def options(self, **kwargs):
        base = dict(
            profile="demo", repo="o/r", commit=TEST_COMMIT,
            identity=self.identity,
            fetcher=self.fetcher(),
        )
        base.update(kwargs)
        return base

    def test_load_decrypts_in_memory(self):
        calls = []
        res = load(**self.options(fetcher=self.fetcher(calls=calls)))
        self.assertEqual(res.profile, "demo")
        self.assertEqual(res.template, "custom")
        for name in FIELDS:
            self.assertEqual(res.values[name], VALUES[name])
            self.assertEqual(res.versions[name], 1)
            self.assertEqual(res.get(name), VALUES[name])
        self.assertEqual(calls, ["demo.meta"] + [f"demo.{n}.coffer" for n in FIELDS])
        apply_env(res, {"api-key": "OPENAI_API_KEY"})
        self.assertEqual(os.environ["OPENAI_API_KEY"], VALUES["api-key"])

    def test_load_from_config_file(self):
        p = os.path.join(self.tmp, "coffer.yaml")
        Path(p).write_text(f"profile: demo\nrepo: o/r\ncommit: {TEST_COMMIT}\n")
        res = load(
            config_path=p,
            identity=self.identity, fetcher=self.fetcher(),
        )
        self.assertEqual(res.values["api-key"], VALUES["api-key"])

    def test_rejects_bad_inputs(self):
        self.assertRaises(CofferError, load, **self.options(profile="other"))
        self.assertRaises(CofferError, load, **self.options(commit="abc"))
        self.assertRaises(CofferError, load, **self.options(min_versions={"api-key": 2}))

    def test_rejects_tampering(self):
        corrupted = dict(self.files)
        b = bytearray(corrupted["demo.api-key.coffer"])
        b[-5] ^= 0xFF
        corrupted["demo.api-key.coffer"] = bytes(b)
        self.assertRaises(CofferError, load, **self.options(fetcher=self.fetcher(corrupted)))

        swapped = dict(self.files)
        swapped["demo.model.coffer"] = self.files["demo.api-key.coffer"]
        self.assertRaises(CofferError, load, **self.options(fetcher=self.fetcher(swapped)))

        injected = dict(self.files)
        injected["demo.meta"] = json.dumps({
            "profile": "demo",
            "template": {"id": "llm", "version": 1, "fields": ["mode", "baseUrl", "api-key", "evil"]},
        }).encode()
        self.assertRaises(CofferError, load, **self.options(fetcher=self.fetcher(injected)))

        missing = dict(self.files)
        del missing["demo.model.coffer"]
        self.assertRaises(CofferError, load, **self.options(fetcher=self.fetcher(missing)))

    def test_parse_project_config(self):
        self.assertEqual(
            _parse_project_config(f"profile: demo\nrepo: o/r\ncommit: {TEST_COMMIT}\n"),
            {"profile": "demo", "repo": "o/r", "commit": TEST_COMMIT, "branch": ""},
        )
        branch_cfg = _parse_project_config("profile: demo\nrepo: o/r\nbranch: users/alice\n")
        self.assertEqual(branch_cfg["branch"], "users/alice")
        self.assertEqual(_config_ref(branch_cfg), "users/alice")
        self.assertEqual(_config_ref({"profile": "demo", "repo": "o/r"}), "main")
        with self.assertRaises(CofferError):
            _parse_project_config("not a mapping")

    def test_load_with_branch_ref(self):
        p = os.path.join(self.tmp, "coffer.yaml")
        Path(p).write_text("profile: demo\nrepo: o/r\nbranch: users/alice\n")
        res = load(config_path=p, identity=self.identity, fetcher=self.fetcher())
        self.assertEqual(res.values["api-key"], VALUES["api-key"])
        res2 = load(**self.options(commit=None, branch="users/alice"))
        self.assertEqual(res2.values["api-key"], VALUES["api-key"])
        self.assertRaises(CofferError, load, **self.options(commit=None, branch="bad..branch"))


class FetcherTests(unittest.TestCase):
    def test_two_step_binary_safe(self):
        cipher = bytes([0, 255, 254, 128, 1])
        sha = "6abd0cbc9d4d66c1d69ece0b92b71fa3742be26a"
        seen = {"contents": 0, "blobs": 0, "ref": None}

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                if "/contents/" in self.path:
                    seen["contents"] += 1
                    seen["ref"] = self.path.split("ref=")[-1]
                    body = json.dumps({"sha": sha}).encode()
                elif "/git/blobs/" in self.path:
                    seen["blobs"] += 1
                    body = json.dumps({
                        "encoding": "base64", "content": base64.b64encode(cipher).decode(),
                    }).encode()
                else:
                    self.send_response(404)
                    self.end_headers()
                    return
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        srv = http.server.HTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=srv.serve_forever, daemon=True)
        thread.start()
        try:
            fetch = _github_fetcher(
                {"repo": "o/r", "commit": TEST_COMMIT}, "token",
                f"http://127.0.0.1:{srv.server_port}",
            )
            self.assertEqual(fetch("demo.api-key.coffer"), cipher)
            self.assertEqual(seen["contents"], 1)
            self.assertEqual(seen["blobs"], 1)
            self.assertEqual(seen["ref"], TEST_COMMIT)
        finally:
            srv.shutdown()
            srv.server_close()
            thread.join(timeout=5)


class RealVaultTests(unittest.TestCase):
    @unittest.skipUnless(os.environ.get("COFFER_SDK_E2E") == "1", "set COFFER_SDK_E2E=1")
    def test_real_vault(self):
        commit = os.environ.get("COFFER_SDK_COMMIT")
        if not commit:
            self.skipTest("set COFFER_SDK_COMMIT to the vault head sha")
        age, _ = age_tools()
        res = load(
            profile="deepseek-v4", repo="ProjAnvil/coffer-vault", commit=commit,
            token=os.environ.get("COFFER_TOKEN"), age_bin=age,
        )
        self.assertEqual(res.values["api-key"], "sk-demo-deepseek-key-1234567890")
        self.assertEqual(res.values["mode"], "openai")
        self.assertEqual(res.values["model"], "deepseek-chat")


if __name__ == "__main__":
    unittest.main()
