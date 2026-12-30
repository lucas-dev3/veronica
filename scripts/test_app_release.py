"""The files of a release of the app, and the installer that reads them."""

import json
import os
import pathlib
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent
NAMES = [
    "Veronica-windows-x64-setup.exe",
    "Veronica-linux-x86_64.AppImage",
    "Veronica-macos.app.tar.gz",
]


def folder(signed=True):
    out = pathlib.Path(tempfile.mkdtemp())
    for name in NAMES:
        (out / name).write_text("#!/bin/sh\nexit 0\n")
        if signed:
            (out / (name + ".sig")).write_text("assinatura de " + name + "\n")
    (out / "Veronica-macos.dmg").write_text("dmg")
    return out


CHANGELOG = """# Novidades

## 1.2.4

- ainda não saiu

## 1.2.3

### Novidades

- tema claro

### Correções

- janela maximizada

## 1.2.2

- antiga
"""


def release(out, version="1.2.3", text=CHANGELOG):
    changelog = pathlib.Path(tempfile.mkdtemp()) / "CHANGELOG.md"
    changelog.write_text(text)
    return subprocess.run(
        [sys.executable, HERE / "app_release.py", out, version, "https://exemplo/v1", changelog],
        capture_output=True,
        text=True,
    )


class Release(unittest.TestCase):
    def test_latest_json_names_each_platform_with_its_signature(self):
        out = folder()
        done = release(out)
        self.assertEqual(done.returncode, 0, done.stderr)
        latest = json.loads((out / "latest.json").read_text())
        self.assertEqual(latest["version"], "1.2.3")
        platforms = latest["platforms"]
        self.assertEqual(sorted(platforms), ["darwin-aarch64", "darwin-x86_64", "linux-x86_64", "windows-x86_64"])
        self.assertEqual(platforms["windows-x86_64"]["url"], "https://exemplo/v1/" + NAMES[0])
        self.assertEqual(platforms["linux-x86_64"]["signature"], "assinatura de " + NAMES[1])
        self.assertEqual(platforms["darwin-aarch64"], platforms["darwin-x86_64"])
        sums = (out / "SHA256SUMS").read_text()
        self.assertIn("  Veronica-macos.dmg\n", sums)
        self.assertNotIn(".sig", sums)

    def test_the_notes_are_the_section_of_the_version_alone(self):
        out = folder()
        self.assertEqual(release(out).returncode, 0)
        notes = json.loads((out / "latest.json").read_text())["notes"]
        self.assertEqual(notes, "### Novidades\n\n- tema claro\n\n### Correções\n\n- janela maximizada")

    def test_nothing_is_published_without_notes(self):
        for text in ["# Novidades\n", "## 1.2.3\n\n## 1.2.2\n\n- antiga\n"]:
            out = folder()
            self.assertNotEqual(release(out, text=text).returncode, 0)
            self.assertFalse((out / "latest.json").exists())

    def test_a_version_goes_out_before_the_mac_and_takes_it_later(self):
        out = folder()
        mac = [out / NAMES[2], out / (NAMES[2] + ".sig"), out / "Veronica-macos.dmg"]
        kept = {file: file.read_text() for file in mac}
        for file in mac:
            file.unlink()
        done = release(out)
        self.assertEqual(done.returncode, 0, done.stderr)
        latest = json.loads((out / "latest.json").read_text())
        self.assertEqual(sorted(latest["platforms"]), ["linux-x86_64", "windows-x86_64"])
        for file, text in kept.items():
            file.write_text(text)
        self.assertEqual(release(out).returncode, 0)
        latest = json.loads((out / "latest.json").read_text())
        self.assertIn("darwin-aarch64", latest["platforms"])
        self.assertIn("  Veronica-macos.dmg\n", (out / "SHA256SUMS").read_text())

    def test_windows_and_linux_are_not_optional(self):
        for name in NAMES[:2]:
            out = folder()
            (out / name).unlink()
            self.assertNotEqual(release(out).returncode, 0)

    def test_a_mac_package_without_signature_is_refused(self):
        out = folder()
        (out / (NAMES[2] + ".sig")).unlink()
        self.assertNotEqual(release(out).returncode, 0)

    def test_nothing_is_published_without_a_signature(self):
        out = folder(signed=False)
        done = release(out)
        self.assertNotEqual(done.returncode, 0)
        self.assertFalse((out / "latest.json").exists())

    def test_a_version_that_is_not_one_is_refused(self):
        self.assertNotEqual(release(folder(), "v1.2").returncode, 0)


class Install(unittest.TestCase):
    def install(self, out):
        home = tempfile.mkdtemp()
        env = {"PATH": os.environ["PATH"], "HOME": home, "VERONICA_DOWNLOAD_BASE": out.as_uri()}
        done = subprocess.run(["sh", HERE.parent / "install.sh"], env=env, capture_output=True, text=True)
        return done, pathlib.Path(home) / ".local/bin/veronica"

    @unittest.skipUnless(sys.platform == "linux" and os.uname().machine == "x86_64", "the AppImage is of x86_64 Linux")
    def test_it_installs_what_was_published_and_refuses_what_differs(self):
        out = folder()
        self.assertEqual(release(out).returncode, 0)
        done, program = self.install(out)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertTrue(os.access(program, os.X_OK))
        (out / NAMES[1]).write_text("outro")
        done, program = self.install(out)
        self.assertNotEqual(done.returncode, 0)
        self.assertFalse(program.exists())


if __name__ == "__main__":
    unittest.main()
