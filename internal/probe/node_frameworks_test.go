package probe_test

import (
	"context"
	"os"
	"path/filepath"
	"runcask/internal/audit"
	"runcask/internal/build"
	"runcask/internal/detect"
	"runcask/internal/jvm"
	"runcask/internal/probe"
	"strings"
	"testing"
	"time"
)

// Opt in with an npm cache containing the versions below. No test installs
// global packages, writes to an external database, or needs an npm registry.
func TestOfflineNodeFrameworks(t *testing.T) {
	cache := os.Getenv("P2A_NODE_CACHE")
	if cache == "" || jvm.FindNode() == "" {
		t.Skip("requires a prepared npm cache and Node.js")
	}
	t.Setenv("npm_config_cache", cache)
	t.Setenv("npm_config_userconfig", os.DevNull)
	t.Setenv("npm_config_registry", "https://registry.npmjs.org")
	t.Setenv("NEXT_TELEMETRY_DISABLED", "1")
	for _, tc := range []struct{ name, db, entry, pkg, source string }{
		{"nextjs", "none", "pages/health.js", `{"name":"rc-next","private":true,"scripts":{"build":"next build --webpack","start":"next start"},"dependencies":{"next":"16.1.6","react":"19.2.4","react-dom":"19.2.4"}}`,
			`export default function Health(){ return <main>runcask-ok</main> }`},
		{"express", "postgresql", "server.js", `{"private":true,"name":"rc-express","main":"./server.js","dependencies":{"express":"5.2.1","pg":"8.16.3"}}`,
			`const app = require('express')()
const {Client} = require('pg')
app.get('/health', async (req,res)=>{
  const db = new Client({connectionString:process.env.DATABASE_URL})
  await db.connect()
  try {res.send((await db.query('SELECT label FROM demo')).rows[0].label)}
  finally {await db.end()}
})
app.listen(Number(process.env.PORT),process.env.HOST)
`},
		{"fastify", "mysql", "api.cjs", `{"private":true,"name":"rc-fastify","scripts":{"start":"node ./api.cjs"},"dependencies":{"fastify":"5.6.2","mysql2":"3.16.0","redis":"5.10.0"}}`,
			`const app = require('fastify')()
const mysql = require('mysql2/promise')
const cache = require('redis').createClient({url:process.env.REDIS_URL})
app.get('/health', async ()=>{
  const db = await mysql.createConnection(process.env.DATABASE_URL)
  try {
    const [rows] = await db.query('SELECT label FROM demo')
    await cache.set('answer',rows[0].label,{EX:20})
    return await cache.get('answer')
  } finally {await db.end()}
})
cache.connect().then(()=>app.listen({port:Number(process.env.PORT),host:process.env.HOST}))
`},
		{"nestjs", "none", "src/main.ts", `{"private":true,"name":"rc-nest","scripts":{"build":"tsc --skipLibCheck --experimentalDecorators --emitDecoratorMetadata --target es2022 --module commonjs --outDir dist src/main.ts","start":"nest start"},"dependencies":{"@nestjs/common":"11.1.11","@nestjs/core":"11.1.11","@nestjs/platform-express":"11.1.11","reflect-metadata":"0.2.2","rxjs":"7.8.2"},"devDependencies":{"typescript":"5.9.3","@types/node":"22.19.3"}}`,
			`import 'reflect-metadata'
import { Module, Controller, Get } from '@nestjs/common'
import { NestFactory } from '@nestjs/core'
@Controller() class Health {
  @Get('health') ready(){return 'runcask-ok'}
}
@Module({controllers:[Health]}) class App {}
NestFactory.create(App).then(app=>app.listen(Number(process.env.PORT),process.env.HOST))
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := t.TempDir()
			write := func(name, body string) {
				t.Helper()
				file := filepath.Join(src, name)
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "nextjs" {
				if os.Getenv("P2A_NEXT_QA") == "" {
					t.Skip("requires cached Next.js platform packages and at least 1 GB free")
				}
				write("next.config.js", "module.exports={experimental:{cpus:1}}")
			}
			cfg := probe.Config{Bundle: filepath.Join(t.TempDir(), "bundle")}
			opts := build.Options{Offline: true, Choices: detect.Choices{DB: tc.db, Health: "/health"}}
			if tc.db == "postgresql" {
				if _, err := os.Stat(jvm.Bin(filepath.Join(jvm.Portable(), "pg17"), "postgres")); err != nil {
					t.Skip("requires portable PostgreSQL")
				}
			}
			if tc.db == "mysql" {
				cfg.MySQLHome = os.Getenv("P2A_MYSQL")
				cfg.Cache = os.Getenv("P2A_REDIS")
				if cfg.MySQLHome == "" || cfg.Cache == "" {
					t.Skip("requires MySQL 8.4 and Redis")
				}
			}
			if tc.db != "none" {
				opts.Choices.SQL = "init.sql"
				write("init.sql", "CREATE TABLE demo(label VARCHAR(50)); INSERT INTO demo VALUES('runcask-ok');")
			}
			write("package.json", tc.pkg)
			write(tc.entry, tc.source)
			rep, err := build.Run(t.Context(), src, cfg.Bundle, opts)
			if err != nil {
				t.Fatal(err)
			}
			if rep.Project.Engine() != tc.name {
				t.Errorf("got framework %s", rep.Project.Engine())
			}
			if tc.name == "nextjs" {
				native := false
				for _, f := range rep.Project.Findings {
					if f.Code == "NATIVE_MODULES" {
						native = true
					}
				}
				if !native {
					t.Error("native SWC dependency not reported")
				}
			}
			risk, err := audit.Scan(t.Context(), cfg.Bundle, false)
			if err != nil {
				t.Fatal(err)
			}
			if err = risk.Check(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
			defer cancel()
			ok := false
			err = probe.Persistent(ctx, cfg, t.TempDir(), func(msg string) { t.Log(msg) }, func(origin string) {
				defer cancel()
				status, body := httpGetBody(t, origin+"/health")
				ok = status == 200 && strings.Contains(body, "runcask-ok")
			})
			if err != nil || !ok {
				t.Fatalf("HTTP ready=%v err=%v", ok, err)
			}
			if err = build.Verify(cfg.Bundle); err != nil {
				t.Fatalf("server changed build files: %v", err)
			}
		})
	}
}
