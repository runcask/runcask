"""Exercise a trusted Mac distribution in an isolated folder with WebKit."""
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time

tools = Path(__file__).resolve().parent
polyglot = sys.argv[2:] == ["--polyglot"]
if sys.platform != "darwin" or (len(sys.argv) != 2 and not polyglot):
    raise SystemExit("On macOS, run python3 tools/ui-smoke.py path/to/Runcask-Mac.zip [--polyglot]")
with tempfile.TemporaryDirectory() as temp:
    root = Path(temp).resolve()
    subprocess.run(["ditto", "-x", "-k", Path(sys.argv[1]).resolve(), root], check=True)
    base = root / "Runcask"
    data = root / "private"
    client = root / "web-test"
    overlay = tools.parent / "desktop/mac/compat.json"
    subprocess.run(["swiftc", "-module-cache-path", os.getenv("CLANG_MODULE_CACHE_PATH", str(root / "cache")),
                    "-vfsoverlay", overlay, "-Xcc", "-ivfsoverlay", "-Xcc", overlay,
                    "-o", client, tools / "studio-smoke.swift"], check=True)
    env = dict(os.environ, RUNCASK_DATA=str(data), P2A_DATA=str(data), P2A_C2C=str(root / "empty"),
               P2A_PANEL="native", P2A_STATE_KEY_DIR=str(root / "keys"), P2A_OPEN_BROWSER="0")
    child = subprocess.Popen([base / "bin/studio"], cwd=base, env=env, stdout=subprocess.DEVNULL)
    try:
        address = data / "studio/url"
        for _ in range(150):
            if address.exists() and address.stat().st_size:
                break
            if child.poll() is not None:
                raise RuntimeError("Studio exited before loading")
            time.sleep(0.1)
        subprocess.run([client, address.read_text(), *sys.argv[2:]], timeout=320, check=True)
        exports = base / "local/exports"
        packages = list(exports.glob("*-Setup.exe"))
        assert len(packages) == 1
        if polyglot:
            mac_apps = list(exports.glob("*-macOS.zip"))
            assert len(mac_apps) == 2
            packages.extend(mac_apps)
        for package in packages:
            assert Path(str(package) + ".sha256").is_file()
    finally:
        if child.poll() is None:
            child.send_signal(signal.SIGINT)
            child.wait(timeout=30)
