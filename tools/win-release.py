"""Package a self-contained portable Windows x64 Runcask workbench ZIP without private data."""
from pathlib import Path
import argparse
import hashlib
import json
import os
import re
import shutil
import sys
import tempfile
import zipfile

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")

BASE = Path(__file__).resolve().parent.parent


def read_tool_version():
    text = (BASE / "internal/detect/scan.go").read_text(encoding="utf-8")
    m = re.search(r'const\s+ToolVersion\s*=\s*"([^"]+)"', text)
    if not m:
        raise SystemExit("无法读取 ToolVersion")
    return m.group(1)


def create(destination, lite=False):
    # Verify runtime SHA-256 manifest consistency first.
    import subprocess
    subprocess.run([sys.executable, "-B", str(BASE / "tools/check-runtimes.py")], check=True)
    output = destination.resolve()
    checksum = output.with_name(output.name + ".sha256")
    if output.suffix != ".zip" or output.exists() or checksum.exists():
        raise SystemExit("请指定未占用的 ZIP 文件名")

    version = read_tool_version()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as folder:
        stage = Path(folder)
        root = stage / "Runcask-Windows"
        root.mkdir()
        (root / "distribution.version").write_text(version + "\n", encoding="ascii")
        (root / "Runcask-Studio.cmd").write_text(
            '@echo off\r\nstart "" "%~dp0bin\\studio.exe" --builder\r\n',
            encoding="ascii",
        )
        files = [
            "bin/runcask.exe",
            "bin/pack.exe",
            "bin/studio.exe",
            "bin/setup-stub.exe",
            "PORTABLE.md",
        ]
        for mac_bin in ("bin/studio", "bin/studio-darwin-arm64"):
            if (BASE / mac_bin).is_file() and not (BASE / mac_bin).is_symlink():
                files.append(mac_bin)
                break
        if not lite:
            files.extend([
                "Windows-C2C/deps/jre.zip",
                "Windows-C2C/deps/mysql.zip",
                "Windows-C2C/deps/dotnet.zip",
                "Windows-C2C/deps/win-x64-based-readytorun.zip",
            ])
        for name in files:
            source = BASE / name
            if source.is_symlink() or not source.is_file():
                raise SystemExit("缺少常规文件 " + name)
            (root / name).parent.mkdir(exist_ok=True, parents=True)
            shutil.copy2(source, root / name)

        for project in ["gradle-shop", "service-group", "python-http", "node-http"]:
            for src in (BASE / "examples" / project).rglob("*"):
                relative = src.relative_to(BASE)
                if src.is_symlink() or not src.is_file() or src.suffix not in {".gradle", ".java", ".sql", ".json", ".py", ".js", ".txt"}:
                    continue
                if set(relative.parts).intersection({"build", ".gradle", "target", "node_modules", "__pycache__", ".venv", "venv"}):
                    continue
                (root / relative).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(src, root / relative)

        sums = {}
        for path in sorted(root.rglob("*")):
            name = path.relative_to(root).as_posix()
            if not path.is_file() or name.startswith("examples/") or name == "distribution.json":
                continue
            digest = hashlib.sha256()
            with path.open("rb") as stream:
                for block in iter(lambda: stream.read(1024 * 1024), b""):
                    digest.update(block)
            sums[name] = digest.hexdigest()
        (root / "distribution.json").write_text(json.dumps(sums, sort_keys=True), encoding="utf-8")

        archive = stage / "release.zip"
        with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED, compresslevel=6) as zf:
            for path in sorted(root.rglob("*")):
                if path.is_file():
                    arcname = path.relative_to(stage).as_posix()
                    comp = zipfile.ZIP_STORED if path.suffix.lower() == ".zip" else zipfile.ZIP_DEFLATED
                    zf.write(path, arcname, compress_type=comp)

        with zipfile.ZipFile(archive, "r") as zf:
            bad = zf.testzip()
            if bad is not None:
                raise SystemExit("ZIP 校验失败: " + bad)

        digest = hashlib.sha256()
        with archive.open("rb") as stream:
            for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                digest.update(chunk)
        side = stage / "digest"
        side.write_text(digest.hexdigest() + "  " + output.name + "\n", encoding="utf-8")
        os.link(side, checksum)
        try:
            os.link(archive, output)
        except Exception:
            checksum.unlink()
            raise
        print("Windows x64 便携打包工作台", output)


if __name__ == "__main__":
    os.umask(0o077)
    cli = argparse.ArgumentParser(description="生成 Windows x64 便携打包工作台分发包")
    cli.add_argument("destination", type=Path)
    cli.add_argument("--lite", action="store_true", help="精简便携版：不含离线运行库，首次使用由工作台或 runcask.exe deps 按需下载并校验 SHA-256")
    args = cli.parse_args()
    create(args.destination, args.lite)
