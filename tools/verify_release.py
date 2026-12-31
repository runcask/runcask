"""Validate both Lite distributions and update only the generated checksum block."""
import argparse
import hashlib
from pathlib import Path
import re
import sys
import zipfile


PLATFORMS = (("Mac", "Runcask"), ("Windows-x64", "Runcask-Windows"))
HEADER = "### SHA-256 Checksums"
BLOCK = re.compile(r"^### SHA-256 Checksums[ \t]*\r?\n(?:[ \t]*\r?\n)*```(?:text)?[ \t]*\r?\n[^`]*^```[ \t]*(?=\r?$)", re.M)


def verified_checksums(folder, tag):
    parsed = re.fullmatch(r"v([0-9]+(?:\.[0-9]+){1,3})(?:-[A-Za-z0-9]+(?:[.-][A-Za-z0-9]+)*)?", tag)
    if not parsed:
        raise ValueError("Expected a version tag, for example v2.0.1 or v2.0.1-rc.1")
    version = parsed.group(1)
    expected, lines = set(), []
    for platform, prefix in PLATFORMS:
        name = f"Runcask-{version}-{platform}-Lite.zip"
        archive = folder / name
        side = folder / (name + ".sha256")
        for file in (archive, side):
            if file.is_symlink() or not file.is_file():
                raise ValueError(f"Missing release file {file.name}")
            expected.add(file.name)
        digest = hashlib.sha256()
        with archive.open("rb") as src:
            for block in iter(lambda: src.read(1024 * 1024), b""):
                digest.update(block)
        line = f"{digest.hexdigest()}  {name}"
        if side.read_text(encoding="ascii").splitlines() != [line]:
            raise ValueError(f"Checksum or filename mismatch for {name}")
        with zipfile.ZipFile(archive) as z:
            marker = f"{prefix}/distribution.version"
            if z.namelist().count(marker) != 1 or z.read(marker).strip() != version.encode("ascii"):
                raise ValueError(f"Unexpected platform or version in {name}")
        lines.append(line)
    if {file.name for file in folder.iterdir()} != expected:
        raise ValueError("Unexpected files in the release directory")
    return "\n".join(lines)


def release_notes(notes, hashes):
    fence = "```"
    block = f"{HEADER}\n{fence}text\n{hashes}\n{fence}"
    headings = re.findall(r"^### SHA-256 Checksums[ \t]*\r?$", notes, re.M)
    if not headings:
        return notes.rstrip() + ("\n\n" if notes.strip() else "") + block + "\n"
    if len(headings) != 1 or not BLOCK.search(notes):
        raise ValueError("Ambiguous checksum section. Keep one generated fenced block.")
    return BLOCK.sub(lambda match: block, notes, count=1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("tag")
    parser.add_argument("notes", type=Path)
    args = parser.parse_args()
    try:
        sums = verified_checksums(args.folder, args.tag)
        sys.stdout.write(release_notes(args.notes.read_text(encoding="utf-8"), sums))
    except (OSError, ValueError, zipfile.BadZipFile) as exc:
        sys.exit(str(exc))
