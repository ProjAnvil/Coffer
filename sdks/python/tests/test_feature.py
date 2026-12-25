"""Feature-level tests for ref selection, branch fetching, and @USER expressions."""
import base64
import hashlib
import http.server
import json
import os
import sys
import tempfile
import threading
import unittest
import urllib.parse
from pathlib import Path

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

from coffer.sdk import (  # noqa: E402
    CofferError,
    EnvExpander,
    _config_ref,
    _github_fetcher,
    _parse_project_config,
    _resolve_config,
    _resolve_user,
    load,
)

from test_coffer import load_fixture  # noqa: E402

COMMIT = "9" * 40


def sha_for(name: str) -> str:
    return hashlib.sha1(name.encode()).hexdigest()


class ConfigRefTests(unittest.TestCase):
    def test_config_ref_table(self):
        cases = [
            (f"profile: demo\nrepo: o/r\ncommit: {COMMIT}\n", COMMIT),
            ("profile: demo\nrepo: o/r\nbranch: users/alice\n", "users/alice"),
            (f"profile: demo\nrepo: o/r\ncommit: {COMMIT}\nbranch: users/alice\n", COMMIT),
            ("profile: demo\nrepo: o/r\n", "main"),
        ]
        for text, want in cases:
            with self.subTest(text=text):
                self.assertEqual(_config_ref(_parse_project_config(text)), want)

    def test_resolve_config_rejects_invalid_refs(self):
        for kwargs in [
            {"commit": "abc"},
            {"commit": "z" * 40},
            {"commit": None, "branch": "bad..branch"},
            {"commit": None, "branch": "users/"},
            {"commit": None, "branch": "x.lock"},
            {"commit": None, "branch": "a//b"},
            {"profile": "", "commit": COMMIT},
            {"repo": "bad", "commit": COMMIT},
        ]:
            opts = {"profile": "demo", "repo": "o/r", "commit": COMMIT}
            opts.update(kwargs)
            with self.subTest(opts=opts):
                self.assertRaises(CofferError, _resolve_config, None, **opts)

    def test_resolve_config_explicit_branch(self):
        cfg = _resolve_config(None, "demo", "o/r", None, "users/alice")
        self.assertEqual(_config_ref(cfg), "users/alice")


class BranchFetcherTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.identity, cls.files = load_fixture()
        cls.sha_to_bytes = {sha_for(k): v for k, v in cls.files.items()}
        cls.refs = []
        cls.query = ""

        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *_args):
                pass

            def do_GET(self):
                parsed = urllib.parse.urlparse(self.path)
                qs = urllib.parse.parse_qs(parsed.query)
                if parsed.path.startswith("/repos/o/r/git/blobs/"):
                    sha = parsed.path.rsplit("/", 1)[-1]
                    data = self.server.sha_to_bytes.get(sha)
                    if data is None:
                        self.send_response(404)
                        self.end_headers()
                        return
                    body = json.dumps({"encoding": "base64", "content": base64.b64encode(data).decode()}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                if parsed.path.startswith("/repos/o/r/contents/"):
                    ref = qs.get("ref", [""])[0]
                    self.server.refs.append(ref)
                    self.server.query = parsed.query
                    name = parsed.path.split("/contents/", 1)[1]
                    if ref != "users/alice" or name not in self.server.files:
                        self.send_response(404)
                        self.end_headers()
                        return
                    body = json.dumps({"sha": sha_for(name)}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)
                    return
                self.send_response(404)
                self.end_headers()

        cls.srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        cls.srv.files = cls.files
        cls.srv.sha_to_bytes = cls.sha_to_bytes
        cls.srv.refs = cls.refs
        cls.base = f"http://127.0.0.1:{cls.srv.server_port}"
        cls.thread = threading.Thread(target=cls.srv.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.srv.shutdown()
        cls.srv.server_close()

    def setUp(self):
        self.refs.clear()
        self.srv.query = ""

    def test_github_fetcher_escapes_branch_ref(self):
        cfg = _parse_project_config("profile: demo\nrepo: o/r\nbranch: users/alice\n")
        fetch = _github_fetcher(cfg, "t", self.base)
        self.assertEqual(fetch("demo.meta"), self.files["demo.meta"])
        self.assertIn("ref=users%2Falice", self.srv.query)

    def test_cross_profile_expansion_uses_branch_ref(self):
        import shutil
        tmp = tempfile.mkdtemp(prefix="coffer-py-branch-")
        self.addCleanup(lambda: shutil.rmtree(tmp, ignore_errors=True))
        Path(tmp, "coffer.yaml").write_text("profile: app\nrepo: o/r\nbranch: users/alice\n", encoding="utf-8")
        e = EnvExpander(tmp, identity=self.identity, token="t", api_base=self.base)
        out = e.expand("${coffer:SECRET}-${coffer:shared.SUFFIX}")
        self.assertEqual(out, "app-SECRET-value-shared-SUFFIX-value")
        self.assertEqual(len(self.refs), 6)
        self.assertTrue(all(r == "users/alice" for r in self.refs))


class UserVariableTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.identity, cls.files = load_fixture()
        cls.tmp = tempfile.mkdtemp(prefix="coffer-py-user-")

    @classmethod
    def tearDownClass(cls):
        import shutil
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def setUp(self):
        self.dir = tempfile.mkdtemp(prefix="coffer-py-userproj-")
        self.home = tempfile.mkdtemp(prefix="coffer-py-userhome-")
        Path(self.dir, "coffer.yaml").write_text("profile: app\nrepo: o/r\nbranch: main\n", encoding="utf-8")
        Path(self.home, ".config", "coffer").mkdir(parents=True)
        self.prev_env = {k: os.environ.get(k) for k in ("COFFER_USER", "HOME")}
        os.environ["HOME"] = self.home
        os.environ.pop("COFFER_USER", None)

    def tearDown(self):
        for k, v in self.prev_env.items():
            if v is None:
                os.environ.pop(k, None)
            else:
                os.environ[k] = v
        import shutil
        shutil.rmtree(self.dir, ignore_errors=True)
        shutil.rmtree(self.home, ignore_errors=True)

    def expander(self):
        return EnvExpander(
            self.dir,
            identity=self.identity,
            fetcher=lambda path: self.files[path],
        )

    def test_user_precedence_and_normalization(self):
        Path(self.home, ".config", "coffer", "config.yaml").write_text("user: App\n", encoding="utf-8")
        self.assertEqual(_resolve_user(), "app")
        self.assertEqual(self.expander().expand("${coffer:@USER.SECRET}"), "app-SECRET-value")

        # COFFER_USER overrides local config; prefix form concatenates.
        os.environ["COFFER_USER"] = "ared"
        self.assertEqual(self.expander().expand("${coffer:sh@USER.SECRET}"), "shared-SECRET-value")

        os.environ["COFFER_USER"] = "Alice_Smith"
        self.assertEqual(_resolve_user(), "alice-smith")

        foreign = "${HOME}/x $HOME ${coffer:${USER}}"
        self.assertEqual(self.expander().expand(foreign), foreign)

        os.environ["COFFER_USER"] = "..."
        with self.assertRaisesRegex(CofferError, "cannot resolve user"):
            self.expander().expand("${coffer:@USER.SECRET}")
        os.environ["COFFER_USER"] = "app"
        with self.assertRaisesRegex(CofferError, "unknown variable"):
            self.expander().expand("${coffer:@TEAM.SECRET}")

    def test_mixed_env_file_with_user_variable(self):
        os.environ["COFFER_USER"] = "App"
        env = os.path.join(self.dir, "mixed.env")
        Path(env).write_text("PLAIN=as-is\nUSER_KEY=${coffer:@USER.SECRET}\nFOREIGN=${HOME}/x\n", encoding="utf-8")
        kv = self.expander().resolve_env_file(env)
        self.assertEqual(kv["PLAIN"], "as-is")
        self.assertEqual(kv["USER_KEY"], "app-SECRET-value")
        self.assertEqual(kv["FOREIGN"], "${HOME}/x")

    def test_expression_boundary_forms_and_one_pass(self):
        os.environ["COFFER_USER"] = "alice-smith"
        e = self.expander()
        for literal in [
            "${coffer:}", "${coffer:", "${coffer:${USER}.SECRET}", "${coffer:app/@USER.SECRET}",
            "$HOME", "${HOME}/x",
        ]:
            self.assertEqual(e.expand(literal), literal)
        for bad in [
            "${coffer:.SECRET}", "${coffer:app.}", "${coffer:app..SECRET}",
            "${coffer:app.SECRET.extra}", "${coffer:@USER}", "${coffer:@USER1.SECRET}",
            "${coffer:@user.SECRET}",
        ]:
            with self.subTest(bad=bad):
                self.assertRaises(CofferError, e.expand, bad)
        self.assertEqual(e.expand("${coffer:SECRET}|${coffer:SECRET}"), "app-SECRET-value|app-SECRET-value")

        # One-pass expansion: decrypted values containing ${...} are not re-expanded.
        class InjectExpander(EnvExpander):
            def _lookup(self, key):
                if key == "INJECT":
                    return "${coffer:SECRET}-${HOME}"
                return super()._lookup(key)

        self.assertEqual(InjectExpander(self.dir, identity=self.identity, fetcher=lambda p: self.files[p])
                         .expand("${coffer:INJECT}"), "${coffer:SECRET}-${HOME}")


class FetcherBoundaryTests(unittest.TestCase):
    def test_invalid_sha_encoding_and_status(self):
        cases = [
            ("bad sha", 200, '{"sha":"short"}', ""),
            ("bad encoding", 200, '{"sha":"' + "a" * 40 + '"}', '{"encoding":"utf8"}'),
            ("404", 404, "", ""),
            ("500", 500, "", ""),
        ]
        for name, status, contents, blob in cases:
            with self.subTest(name=name):
                class Handler(http.server.BaseHTTPRequestHandler):
                    def log_message(self, *_args):
                        pass

                    def do_GET(self):
                        self.send_response(status)
                        self.end_headers()
                        if status == 200:
                            body = (contents if "/contents/" in self.path else blob).encode()
                            self.wfile.write(body)

                srv = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
                t = threading.Thread(target=srv.serve_forever, daemon=True)
                t.start()
                try:
                    cfg = _parse_project_config("profile: demo\nrepo: o/r\nbranch: main\n")
                    fetch = _github_fetcher(cfg, "t", f"http://127.0.0.1:{srv.server_port}")
                    self.assertRaises(CofferError, fetch, "demo.meta")
                finally:
                    srv.shutdown()
                    srv.server_close()

    def test_min_versions_floor_on_branch(self):
        identity, files = load_fixture()
        fetcher = lambda path: files[path]
        load(profile="app", repo="o/r", branch="users/alice", identity=identity, fetcher=fetcher)
        load(profile="app", repo="o/r", branch="users/alice", identity=identity,
             fetcher=fetcher, min_versions={"SECRET": 1})
        self.assertRaises(CofferError, load, profile="app", repo="o/r", branch="users/alice",
                          identity=identity, fetcher=fetcher, min_versions={"SECRET": 2})


if __name__ == "__main__":
    unittest.main()
