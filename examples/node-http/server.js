const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');

const host = process.env.HOST || '127.0.0.1';
const port = Number(process.env.PORT || 3000);
const dataDir = process.env.RUNCASK_DATA_DIR || '';

function nextVisit() {
  if (!dataDir) return 1;
  const counterFile = path.join(dataDir, 'visits.txt');
  let count = 0;
  try {
    count = Number(fs.readFileSync(counterFile, 'utf8').trim()) || 0;
  } catch {}
  count += 1;
  fs.mkdirSync(dataDir, { recursive: true });
  fs.writeFileSync(counterFile, String(count), 'utf8');
  return count;
}

const server = http.createServer((req, res) => {
  const route = req.url.split('?', 1)[0];
  if (route === '/health' || req.headers['x-runcask-probe'] === 'ready') {
    const body = JSON.stringify({ status: 'ok', runtime: 'node' });
    res.writeHead(200, { 'Content-Type': 'application/json; charset=utf-8' });
    res.end(body);
    return;
  }
  if (route !== '/' || req.method !== 'GET') {
    res.writeHead(route !== '/' ? 404 : 405);
    res.end();
    return;
  }
  const count = nextVisit();
  const html = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>Runcask Node.js 示例</title></head>
<body style="font-family:system-ui,sans-serif;max-width:520px;margin:64px auto;line-height:1.6">
<h1>Runcask Node.js HTTP 示例</h1>
<p>当前累计访问次数：<strong>${count}</strong></p>
<p>${dataDir ? '访问次数已保存到本机' : '未启用持久化'}</p>
</body></html>`;
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' });
  res.end(html);
});

server.listen(port, host);
for (const sig of ['SIGINT', 'SIGTERM']) {
  process.on(sig, () => server.close(() => process.exit(0)));
}
