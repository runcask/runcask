"""Offline regression tests for the release gate. No GitHub credentials or API calls."""
import hashlib
from pathlib import Path
import tempfile
import unittest
import zipfile

from verify_release import HEADER, PLATFORMS, release_notes, verified_checksums


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.root = Path(root.name)
        self.files = [self.make_archive(p, prefix, "2.0.1") for p, prefix in PLATFORMS]

    def make_archive(self, platform, prefix, version):
        path = self.root / f"Runcask-2.0.1-{platform}-Lite.zip"
        with zipfile.ZipFile(path, "w") as archive:
            archive.writestr(f"{prefix}/distribution.version", version + "\n")
        h = hashlib.sha256(path.read_bytes()).hexdigest()
        line = f"{h}  {path.name}"
        side = self.root / (path.name + ".sha256")
        side.write_bytes((line + ("\r\n" if platform.startswith("Windows") else "\n")).encode())
        return path, side, line

    def test_tags_and_both_platforms(self):
        for tag in ("v2.0.1", "v2.0.1-rc.1"):
            self.assertEqual(verified_checksums(self.root, tag).splitlines(), [f[2] for f in self.files])
        for tag in ("v2.0.2", "v2.0.1-other/path", "main"):
            with self.assertRaises(ValueError):
                verified_checksums(self.root, tag)

    def test_wrong_version_or_platform(self):
        for prefix, version in (("Runcask", "1.0.0"), ("Runcask-Windows", "2.0.1")):
            self.make_archive("Mac", prefix, version)
            with self.assertRaises(ValueError):
                verified_checksums(self.root, "v2.0.1")

    def test_reject_incomplete_or_stale_files(self):
        path, side, line = self.files[1]
        extra = self.root / "other-file"
        extra.touch()
        with self.assertRaises(ValueError):
            verified_checksums(self.root, "v2.0.1")
        extra.unlink()
        for value in (line.replace(path.name, "wrong.zip"), line + "\nextra", "f" * 64 + "  " + path.name):
            side.write_text(value + "\n", encoding="ascii")
            with self.assertRaises(ValueError):
                verified_checksums(self.root, "v2.0.1")
        side.unlink()
        with self.assertRaises(ValueError):
            verified_checksums(self.root, "v2.0.1")

    def test_preserve_notes_and_refresh_checksums(self):
        notes = "## Release\n\nUser edits."
        footer = "\n### Additional notes\nContent to keep.\n"
        hashes = verified_checksums(self.root, "v2.0.1")
        first = release_notes(notes, "old data")
        result = release_notes((first + footer).replace("\n", "\r\n"), hashes)
        self.assertTrue(result.startswith(notes.replace("\n", "\r\n")))
        self.assertTrue(result.endswith(footer.replace("\n", "\r\n")))
        self.assertNotIn("old data", result)
        self.assertIn(hashes, result)
        self.assertEqual(result.count(HEADER), 1)
        self.assertEqual(release_notes(result, hashes), result)

    def test_conflicting_notes(self):
        for body in (HEADER + "\nHandwritten text", release_notes("", "first") + HEADER):
            with self.assertRaises(ValueError):
                release_notes(body, "new")


if __name__ == "__main__":
    unittest.main()
