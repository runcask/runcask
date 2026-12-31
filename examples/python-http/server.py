import json
import os
import signal
import sqlite3
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

HOST = os.environ.get("HOST", "127.0.0.1")
PORT = int(os.environ.get("PORT", "8000"))
SQLITE_PATH = os.environ.get("SQLITE_PATH", "")


class LocalHTTPServer(HTTPServer):
    allow_reuse_address = True

    def server_bind(self):
        # Skip socket.getfqdn() reverse DNS lookup, which can stall for 30s+ on isolated macOS hosts.
        self.socket.bind(self.server_address)
        self.server_address = self.socket.getsockname()
        self.server_name = HOST
        self.server_port = self.server_address[1]


def next_visit():
    if not SQLITE_PATH:
        return 1
    conn = sqlite3.connect(SQLITE_PATH)
    try:
        conn.execute("CREATE TABLE IF NOT EXISTS visits (id INTEGER PRIMARY KEY AUTOINCREMENT, note TEXT)")
        conn.execute("INSERT INTO visits (note) VALUES ('python-http')")
        conn.commit()
        count = conn.execute("SELECT COUNT(*) FROM visits").fetchone()[0]
        return int(count)
    finally:
        conn.close()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, format, *args):
        return

    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path == "/health" or self.headers.get("X-Runcask-Probe") == "ready":
            body = json.dumps({"status": "ok", "runtime": "python"}).encode("utf-8")
            self.send_response(200)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return

        if path != "/":
            self.send_response(404)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return

        count = next_visit()
        html = f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>Runcask Python 示例</title></head>
<body style="font-family:system-ui,sans-serif;max-width:520px;margin:64px auto;line-height:1.6">
<h1>Runcask Python + SQLite 示例</h1>
<p>当前累计访问次数：<strong>{count}</strong></p>
<p>{"已保存到本机 SQLite 数据库" if SQLITE_PATH else "未启用持久化"}</p>
</body></html>""".encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(html)))
        self.end_headers()
        self.wfile.write(html)


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
    try:
        LocalHTTPServer((HOST, PORT), Handler).serve_forever()
    except (KeyboardInterrupt, SystemExit):
        pass
