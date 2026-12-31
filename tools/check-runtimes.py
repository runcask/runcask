"""Validate pinned values in the self-contained downloaders and Go installers."""
import json
import re
import sys
from pathlib import Path

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8", errors="replace")
if hasattr(sys.stderr, "reconfigure"):
    sys.stderr.reconfigure(encoding="utf-8", errors="replace")

ROOT = Path(__file__).resolve().parent.parent
HASH = re.compile(r"\b[0-9a-f]{64}\b")


def check(manifest):
    components = manifest["components"]
    seen = set()
    sources = {}
    for filename, keys in manifest["checks"].items():
        body = (ROOT / filename).read_text(encoding="utf-8")
        sources[filename] = body
        rows = [line for line in body.splitlines() if HASH.search(line)]
        if len(rows) != len(keys):
            raise ValueError(f"{filename} 校验值数量与运行库清单不一致")
        for name, line in zip(keys, rows):
            seen.add(name)
            item = components[name]
            if HASH.findall(line) != [item["sha256"]]:
                raise ValueError(f"{filename} 的 {name} 与清单不一致")
            if filename.endswith("kit.go") and "prefix" in item:
                if f'"{name}", "{item["prefix"]}"' not in line:
                    raise ValueError(f"{name} 解压前缀不一致")
            if filename.endswith("stage-windows.sh") and not line.endswith("  " + name):
                raise ValueError(f"{name} 预装文件名不一致")
            if "archive" in item and not filename.endswith("kit.go"):
                expected = item["archive"]
                if filename.endswith("portable.sh"):
                    expected = "/" + expected.removesuffix(".jar") + " "
                if expected not in line:
                    raise ValueError(f"{filename} 的 {name} 下载文件名不一致")
    if seen != set(components):
        raise ValueError("运行库清单中存在未校验的条目")
    portable = sources["tools/portable.sh"]
    if components["pg17-macos-intel"]["version"] != components["pg17-macos"]["version"]:
        raise ValueError("Mac PostgreSQL 版本不一致")
    for osname in ("mac", "win"):
        name = "pg17-macos" if osname == "mac" else "pg17-windows-jar"
        version = components[name]["version"]
        if f"/${osname}/{version}/${osname}-{version}.jar" not in portable:
            raise ValueError(f"PostgreSQL {osname} 版本不一致")
        for part in ("pg17-windows.txz", "pg17-windows-tree"):
            if components[part]["version"] != version:
                raise ValueError("PostgreSQL 的压缩包与解压清单版本不同")
    home = (ROOT / "internal/jvm/home.go").read_text(encoding="utf-8")
    for key in ("gradle", "gradle9"):
        release = "gradle-" + components[key]["version"]
        if release not in portable or release not in home:
            raise ValueError(f"{key} 版本不一致")
    if "/" + components["dotnet.zip"]["version"] + "/coreclr.dll" not in sources["internal/probe/kit.go"]:
        raise ValueError(".NET 路径与清单不一致")
    print(f"已核对 {len(seen)} 项运行库和组件")


if __name__ == "__main__":
    check(json.loads((ROOT / "tools/runtimes.json").read_text(encoding="utf-8")))
