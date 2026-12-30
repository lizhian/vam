"""Offline release contract. Run with python3 -m unittest discover -s tools."""
import hashlib
import json
import shutil
import subprocess
import sys
import tempfile
import tomllib
import unittest
from pathlib import Path

import release


# These are public download names. Keep this fixture independent of the
# command that drives the workflow, including the Debian and NSIS exceptions.
DOWNLOADS = {
    "vam-2.3.4-darwin-amd64.dmg",
    "vam-2.3.4-darwin-amd64.zip",
    "vam-2.3.4-darwin-arm64.dmg",
    "vam-2.3.4-darwin-arm64.zip",
    "vam-2.3.4-linux-amd64.tar.gz",
    "vam-2.3.4-linux-arm64.tar.gz",
    "vam_2.3.4_amd64.deb",
    "vam_2.3.4_arm64.deb",
    "vam-2.3.4-windows-amd64-setup.exe",
    "vam-2.3.4-windows-amd64.zip",
    "vam-2.3.4-windows-arm64-setup.exe",
    "vam-2.3.4-windows-arm64.zip",
}


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name) / "release fixture"
        self.script = self.root / "tools/release.py"
        self.script.parent.mkdir(parents=True)
        shutil.copyfile(release.__file__, self.script)
        self.packages = self.root / "packages"
        self.packages.mkdir()

    def command(self, *args, success=True):
        result = subprocess.run(
            [sys.executable, self.script, *args], cwd=self.root,
            capture_output=True, text=True, check=False,
        )
        if success:
            self.assertEqual(result.returncode, 0, result.stderr)
        else:
            self.assertNotEqual(result.returncode, 0, result.stdout)
        return result.stdout

    def test_checked_in_version_matches_manifest(self):
        app = tomllib.loads((release.ROOT / "viva.toml").read_text())["app"]
        version = (release.ROOT / "internal/version/version.txt").read_text()
        self.assertEqual(version, app["version"] + "\n")
        self.assertEqual(release.version_of("v" + app["version"]), app["version"])
        self.assertEqual(app["executable"], "vam")

    def test_strict_tags(self):
        for tag in ("v0.0.0", "v1.20.300"):
            self.assertEqual(release.version_of(tag), tag[1:])
        for tag in ("", "1.2.3", "v01.2.3", "v1.02.3", "v1.2.3-rc", "v1.2.3\n", "v1.2.3/other"):
            with self.subTest(tag=tag), self.assertRaises(ValueError):
                release.version_of(tag)

    def test_prepare_only_changes_app_version(self):
        before = b'[app]\r\nversion = "1.0.0" # app\r\n\r\n[build]\r\nversion = "7"\r\n'
        manifest = self.root / "viva.toml"
        manifest.write_bytes(before)
        version = self.root / "internal/version/version.txt"
        version.parent.mkdir(parents=True)
        version.write_text("1.0.0\n")
        for _ in range(2):
            self.command("prepare", "v2.3.4")
            self.assertEqual(manifest.read_bytes(), before.replace(b"1.0.0", b"2.3.4"))
            self.assertEqual(version.read_bytes(), b"2.3.4\n")

    def test_prepare_changes_only_the_parsed_version(self):
        version = self.root / "internal/version/version.txt"
        version.parent.mkdir(parents=True)
        version.write_text("1.4.0\n")
        manifest = self.root / "viva.toml"
        for header, value in [("[ app ]", '"1.4.0"'), ("[app]", "'1.4.0'")]:
            with self.subTest(header=header):
                original = (
                    f"{header}\nversion = {value}\n"
                    '[mac.info]\nHelpText = """\n[app]\nversion = "4" # example\n"""\n'
                )
                manifest.write_text(original)
                self.command("prepare", "v2.3.4")
                expected = original.replace("1.4.0", "2.3.4")
                self.assertEqual(manifest.read_text(), expected)
                self.assertEqual(tomllib.loads(expected)["app"]["version"], "2.3.4")
                self.assertEqual(version.read_text(), "2.3.4\n")

    def test_prepare_replaces_escaped_version_without_editing_other_values(self):
        prefix = '[build]\nversion = "1.4.0"\n[app]\n'
        original = prefix + r'version = "1.4.\u0030" # release' + "\n"
        self.assertEqual(tomllib.loads(original)["app"]["version"], "1.4.0")
        self.assertEqual(
            release.manifest_with_version(original, "2.3.4"),
            prefix + 'version = "2.3.4" # release\n',
        )

    def test_prepare_follows_quoted_and_dotted_version_keys(self):
        for key in ('[app]\n"version"', "[app]\n'version'", 'app.version', '"app" . "version"'):
            with self.subTest(key=key):
                original = key + r' = "1.4.\u0030" # release' + "\n"
                self.assertEqual(
                    release.manifest_with_version(original, "2.3.4"),
                    key + ' = "2.3.4" # release\n',
                )

    def test_unrelated_toml_values_before_app_are_preserved(self):
        for other in ('"""example"""', r'"x\"y"', 'nan', '"1.4.0" # another table'):
            with self.subTest(other=other):
                prefix = f"[mac.info]\nversion = {other}\n"
                text = prefix + '[app]\nversion = "1.4.0"\n'
                self.assertEqual(
                    release.manifest_with_version(text, "2.3.4"),
                    prefix + '[app]\nversion = "2.3.4"\n',
                )

    def test_bad_manifest_does_not_change_either_file(self):
        version = self.root / "internal/version/version.txt"
        version.parent.mkdir(parents=True)
        manifest = self.root / "viva.toml"
        for body in ('[build]\nversion = "7"\n', '[app]\nversion = "1"\nversion = "2"\n'):
            with self.subTest(body=body):
                version.write_text("1.0.0\n")
                manifest.write_text(body)
                self.command("prepare", "v2.3.4", success=False)
                self.assertEqual(manifest.read_text(), body)
                self.assertEqual(version.read_text(), "1.0.0\n")

    def test_matrix_drives_six_builds_and_exact_uploads(self):
        output = self.command("matrix", "v2.3.4")
        self.assertEqual(len(output.splitlines()), 1, "GITHUB_OUTPUT needs a single line")
        rows = json.loads(output)["include"]
        self.assertEqual(len(rows), 6)
        uploaded = []
        expected = {
            "darwin": ("macos-15-intel", "dmg,zip", "bin/packages/vam.app"),
            "linux": ("ubuntu-24.04", "tar.gz,deb", "bin/packages"),
            "windows": ("ubuntu-24.04", "nsis,zip", "bin/packages"),
        }
        for row in rows:
            target, arch = row["target"], row["arch"]
            self.assertIn(arch, ("amd64", "arm64"))
            self.assertEqual((row["runner"], row["formats"], row["output"]), expected[target])
            paths = row["artifacts"].splitlines()
            self.assertEqual(len(paths), 2)
            self.assertTrue(all(str(Path(path).parent) == "bin/packages" for path in paths))
            names = {Path(path).name for path in paths}
            self.assertEqual(names, release.expected("2.3.4", target, arch))
            uploaded.extend(names)
        self.assertCountEqual(uploaded, DOWNLOADS)
        self.command("matrix", "v2.3.4\nextra=malformed", success=False)

    def test_verify_target_and_reject_partial_selection(self):
        for ext in ("zip", "dmg"):
            (self.packages / ("vam-2.3.4-darwin-arm64." + ext)).write_bytes(b"package")
        (self.packages / "vam.app").mkdir()
        target = ("--target", "darwin", "--arch", "arm64")
        args = ("v2.3.4", "--dir", self.packages)
        self.command("verify", *args, *target)
        for selection in (target[:2], target[2:], ("--target", "unknown", "--arch", "arm64")):
            self.command("verify", *args, *selection, success=False)
        self.command("checksums", *args, *target, success=False)
        self.assertFalse((self.packages / "SHA256SUMS").exists())

    def test_checksums_cover_the_public_matrix_in_stable_order(self):
        for name in DOWNLOADS:
            (self.packages / name).write_bytes(name.encode())
        self.command("checksums", "v2.3.4", "--dir", self.packages)
        expected = "".join(
            f"{hashlib.sha256(name.encode()).hexdigest()}  {name}\n" for name in sorted(DOWNLOADS)
        )
        self.assertEqual((self.packages / "SHA256SUMS").read_text(), expected)

    def test_verify_fails_for_missing_empty_foreign_or_linked_file(self):
        for name in DOWNLOADS:
            (self.packages / name).write_bytes(b"package")
        selected = self.packages / sorted(DOWNLOADS)[0]
        for kind in ("missing", "empty", "extra", "link"):
            with self.subTest(kind=kind):
                selected.unlink()
                if kind == "empty":
                    selected.touch()
                if kind == "extra":
                    selected.write_bytes(b"package")
                    (self.packages / "extra").touch()
                if kind == "link":
                    selected.symlink_to(self.script)
                self.command("checksums", "v2.3.4", "--dir", self.packages, success=False)
                self.assertFalse((self.packages / "SHA256SUMS").exists())
                (self.packages / "extra").unlink(missing_ok=True)
                selected.unlink(missing_ok=True)
                selected.write_bytes(b"package")
