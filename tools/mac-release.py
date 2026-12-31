"""Package the Mac builder without project data, caches, profiles, or signing secrets."""
from pathlib import Path
import argparse
import hashlib
import plistlib
import json
import os
import shutil
import subprocess
import tempfile

BASE = Path(__file__).resolve().parent.parent


def run(*args):
    subprocess.run([str(a) for a in args], check=True)


def create(destination, local, identity, profile, compat_154=False, lite=False):
    run("python3", "-B", BASE / "tools/check-runtimes.py")
    output = destination.resolve()
    checksum = output.with_name(output.name + ".sha256")
    if output.suffix != ".zip" or output.exists() or checksum.exists():
        raise SystemExit("请指定未占用的 ZIP 文件名")
    if not local and not identity.startswith("Developer ID Application: "):
        raise SystemExit("正式构建需要 Developer ID Application 身份")
    if profile and local:
        raise SystemExit("本地测试包不提交公证")
    with tempfile.TemporaryDirectory(dir=output.parent) as folder:
        stage = Path(folder)
        root = stage / "Runcask"
        app = root / "Runcask.app"
        root.mkdir()
        run("ditto", "--noextattr", "--noqtn", BASE / app.name, app)
        version = subprocess.check_output([BASE / "bin/studio", "--version"], timeout=10, text=True).strip()
        with (app / "Contents/Info.plist").open("rb") as f:
            if plistlib.load(f)["CFBundleShortVersionString"] != version:
                raise SystemExit("Mac 界面与工作台版本不同，请先重新构建")
        (root / "distribution.version").write_text(version + "\n", encoding="ascii")
        files = ["bin/studio", "bin/pack", "bin/runcask", "bin/studio.exe", "bin/setup-stub.exe",
                 "tools/java-runtimes.sh", "tools/portable.sh", "PORTABLE.md"]
        if not compat_154:
            files.append("tools/windows-deps.sh")
        if not lite:
            for component in ["jre.zip", "mysql.zip", "dotnet.zip", "win-x64-based-readytorun.zip"]:
                files.append("Windows-C2C/deps/" + component)
        for name in files:
            source = BASE / name
            if source.is_symlink() or not source.is_file():
                raise SystemExit("缺少常规文件 " + name)
            (root / name).parent.mkdir(exist_ok=True, parents=True)
            shutil.copy2(source, root / name)
        if compat_154:
            # Keep the 1.5.4 fixed 17-entry top-level manifest layout while still shipping
            # windows-deps.sh sealed inside Runcask.app/Contents/Resources/ for one-click repair.
            dep_script = BASE / "tools/windows-deps.sh"
            if dep_script.is_symlink() or not dep_script.is_file():
                raise SystemExit("缺少常规文件 tools/windows-deps.sh")
            res_target = app / "Contents/Resources/windows-deps.sh"
            res_target.parent.mkdir(exist_ok=True, parents=True)
            shutil.copy2(dep_script, res_target)
        for project in ["gradle-shop", "service-group", "python-http", "node-http"]:
            for src in (BASE / "examples" / project).rglob("*"):
                relative = src.relative_to(BASE)
                if src.is_symlink() or not src.is_file() or src.suffix not in {".gradle", ".java", ".sql", ".json", ".py", ".js", ".txt"}:
                    continue
                if set(relative.parts).intersection({"build", ".gradle", "target", "node_modules", "__pycache__", ".venv", "venv"}):
                    continue
                (root / relative).parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(src, root / relative)
        flags = ["--force", "--sign", "-" if local else identity]
        if not local:
            flags.extend(["--options", "runtime", "--timestamp"])
        for executable in [root / "bin" / n for n in ("runcask", "studio", "pack")] + [app]:
            run("codesign", *flags, executable)
            run("codesign", "--verify", "--deep", "--strict", executable)
        def write_receipt():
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
        write_receipt()
        archive = stage / "release.zip"
        run("ditto", "-c", "-k", "--keepParent", root, archive)
        if profile:
            run("xcrun", "notarytool", "submit", archive, "--keychain-profile", profile, "--wait")
            run("xcrun", "stapler", "staple", app)
            run("xcrun", "stapler", "validate", app)
            write_receipt()
            archive = stage / "stapled.zip"
            run("ditto", "-c", "-k", "--keepParent", root, archive)
        run("unzip", "-tq", archive)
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
        print("本地试用包" if local else "Developer ID 签名包", output)


if __name__ == "__main__":
    os.umask(0o077)
    cli = argparse.ArgumentParser(description="生成 Mac 工作台分发包")
    cli.add_argument("destination", type=Path)
    choice = cli.add_mutually_exclusive_group(required=True)
    choice.add_argument("--local", action="store_true", help="仅作本地测试，使用临时签名")
    choice.add_argument("--identity", help="钥匙串中的 Developer ID Application 身份")
    cli.add_argument("--notarize", metavar="KEYCHAIN_PROFILE", help="明确提交到 Apple 公证服务")
    cli.add_argument("--compat-154", action="store_true", help="生成兼容 Runcask 1.5.4 旧更新器清单布局的过渡分发包")
    cli.add_argument("--lite", action="store_true", help="精简便携版：不含离线运行库，首次使用由工作台或 runcask deps 按需下载并校验 SHA-256")
    args = cli.parse_args()
    if args.compat_154 and args.lite:
        raise SystemExit("--compat-154 与 --lite 不能同时使用")
    create(args.destination, args.local, args.identity, args.notarize, args.compat_154, args.lite)
