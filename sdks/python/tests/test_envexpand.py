"""EnvExpander: ${coffer:<key>} expression resolution over env files."""
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

from coffer.sdk import CofferError, EnvExpander  # noqa: E402

from test_coffer import load_fixture  # noqa: E402

COMMIT = "9" * 40


def make_env_fixture():
    """The committed vector set's app/shared profiles."""
    identity, files = load_fixture()
    tmp = tempfile.mkdtemp(prefix="coffer-envfixture-")
    return identity, files, tmp


class EnvExpanderTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.identity, cls.files, cls.tmp = make_env_fixture()
        cls.dir = tempfile.mkdtemp(prefix="coffer-envproject-")
        with open(os.path.join(cls.dir, "coffer.yaml"), "w", encoding="utf-8") as f:
            f.write(f"profile: app\nrepo: o/r\ncommit: {COMMIT}\n")

    def fetch(self, path):
        return self.files[path]

    def expander(self):
        return EnvExpander(self.dir, identity=self.identity, fetcher=self.fetch)

    def test_expand_pinned_and_cross_profile(self):
        e = self.expander()
        out = e.expand("pre-${coffer:SECRET}-mid-${coffer:shared.SUFFIX}-post")
        self.assertEqual(out, "pre-app-SECRET-value-mid-shared-SUFFIX-value-post")

    def test_foreign_expressions_pass_through(self):
        self.assertEqual(self.expander().expand("${HOME}/x"), "${HOME}/x")

    def test_resolve_env_file_mixed(self):
        env = os.path.join(self.dir, "test.env")
        with open(env, "w", encoding="utf-8") as f:
            f.write("# comment\n\nPLAIN=as-is\nMIX=${coffer:SECRET}-${coffer:shared.SUFFIX}\nCROSS=${coffer:shared.SECRET}\n")
        kv = self.expander().resolve_env_file(env)
        self.assertEqual(kv["PLAIN"], "as-is")
        self.assertEqual(kv["MIX"], "app-SECRET-value-shared-SUFFIX-value")
        self.assertEqual(kv["CROSS"], "shared-SECRET-value")

    def test_expand_user_variable(self):
        prev = os.environ.get("COFFER_USER")
        os.environ["COFFER_USER"] = "App"
        try:
            self.assertEqual(self.expander().expand("${coffer:@USER.SECRET}"), "app-SECRET-value")
            with self.assertRaisesRegex(CofferError, "unknown variable"):
                self.expander().expand("${coffer:@FOO.SECRET}")
            with self.assertRaisesRegex(CofferError, "has no field"):
                self.expander().expand("${coffer:app.@USER}")
        finally:
            if prev is None:
                os.environ.pop("COFFER_USER", None)
            else:
                os.environ["COFFER_USER"] = prev

    def test_missing_field_is_loud(self):
        env = os.path.join(self.dir, "bad.env")
        with open(env, "w", encoding="utf-8") as f:
            f.write("X=${coffer:NOPE}\n")
        with self.assertRaisesRegex(CofferError, "NOPE"):
            self.expander().resolve_env_file(env)


if __name__ == "__main__":
    unittest.main()
