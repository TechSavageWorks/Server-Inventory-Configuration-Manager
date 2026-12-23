"""Rule 439: a change of only the version, its notes and the handoff keeps the CI fingerprints."""
import os
import pathlib
import shutil
import subprocess
import tempfile
import unittest

ROOT = pathlib.Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "scripts" / "ci_fingerprint.sh"

MAIN = 'package main\n\nconst (\n\tappVersion         = "{v}"\n\tcollectorVersion   = "{v}"\n)\n\nfunc main() {{ {body} }}\n'
COLLECTOR = "param()\n$scriptVersion = '{v}'\nWrite-Host 'x'\n"


class FingerprintTest(unittest.TestCase):
    def setUp(self):
        self.dir = tempfile.mkdtemp()
        self.git("init", "-q")
        self.git("config", "user.email", "ci@example.com")
        self.git("config", "user.name", "ci")

    def tearDown(self):
        shutil.rmtree(self.dir, ignore_errors=True)

    def git(self, *args):
        return subprocess.run(["git", *args], cwd=self.dir, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, version, body="", notes=(), linux=False):
        app = pathlib.Path(self.dir, "src", "app")
        app.mkdir(parents=True, exist_ok=True)
        (app / "main.go").write_text(MAIN.format(v=version, body=body), encoding="utf-8")
        (app / "Export-ServerInventory.ps1").write_text(COLLECTOR.format(v=version), encoding="utf-8")
        pathlib.Path(self.dir, "DEVELOPMENT_HANDOFF.md").write_text(f"## {version} prepared\n", encoding="utf-8")
        rn = pathlib.Path(self.dir, "docs", "release-notes")
        rn.mkdir(parents=True, exist_ok=True)
        for n in notes:
            (rn / f"{n}.md").write_text(f"# {n}\n\n- A change.\n", encoding="utf-8")
        pathlib.Path(self.dir, "release").mkdir(exist_ok=True)
        pathlib.Path(self.dir, "release", "VERSION").write_text(version + "\n", encoding="utf-8")
        self.git("add", "-A")
        self.git("commit", "-q", "-m", version)
        env = dict(os.environ)
        env.pop("GIT_INDEX_FILE", None)
        return subprocess.run(["bash", str(SCRIPT), *(["--linux"] if linux else [])], cwd=self.dir, check=True, capture_output=True, text=True, env=env).stdout.strip()

    def test_version_and_notes_only_keep_the_fingerprint(self):
        before = self.commit("3.6.58", notes=["3.6.58"])
        after = self.commit("3.6.59", notes=["3.6.58", "3.6.59"])
        self.assertEqual(before, after)

    def test_the_linux_fingerprint_is_kept_too(self):
        before = self.commit("3.6.58", notes=["3.6.58"], linux=True)
        after = self.commit("3.6.59", notes=["3.6.58", "3.6.59"], linux=True)
        self.assertEqual(before, after)

    def test_any_other_change_to_main_changes_it(self):
        before = self.commit("3.6.58")
        after = self.commit("3.6.59", body="println()")
        self.assertNotEqual(before, after)

    def test_any_other_change_changes_the_linux_one(self):
        before = self.commit("3.6.58", linux=True)
        after = self.commit("3.6.59", body="println()", linux=True)
        self.assertNotEqual(before, after)


if __name__ == "__main__":
    unittest.main()
