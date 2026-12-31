<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/wordmark-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/brand/wordmark.svg">
    <img src="docs/brand/wordmark.svg" alt="Runcask" height="56">
  </picture>
</p>

<p align="center">
  <b>English</b> | <a href="README.md">简体中文</a> | <a href="CHANGELOG.md">Changelog</a>
</p>

> **Package local Java, Python, and Node.js backend/fullstack projects on macOS or Windows x64 into standalone Windows x64 `.exe` and macOS `.app.zip` desktop applications with local data persistence.**

[![CI](https://github.com/runcask/runcask/actions/workflows/ci.yml/badge.svg)](https://github.com/runcask/runcask/actions/workflows/ci.yml)
[![Version](https://img.shields.io/badge/version-2.0.1-18181b.svg)](CHANGELOG.md)
[![Go](https://img.shields.io/badge/Go-1.25%2B%20stdlib%20only-00add8.svg)](#build-from-source)
[![Builder](https://img.shields.io/badge/Builder-macOS%20%26%20Windows%20x64-333333.svg)](#quick-start)
[![Target](https://img.shields.io/badge/Target-Windows%20x64%20%26%20macOS-0078d4.svg)](#quick-start)
[![License](https://img.shields.io/badge/License-MIT-10695c.svg)](LICENSE)

Runcask is a **zero-external-Go-dependency** (pure Go standard library) cross-platform packaging workbench and CLI suite. On either **macOS** or **Windows x64**, it scans, audits, builds, and packages **Java (Maven / Gradle / executable JAR & WAR), Python (FastAPI / Flask / Django / HTTP), and Node.js (Express / NestJS / Next.js / Fastify / HTTP)** projects—bundling only the required offline runtimes (JRE 8/17/21/25 for Java, MySQL 8.4 / PostgreSQL 17 / H2 / SQLite, Microsoft Garnet Redis-compatible cache)—into standalone **Windows x64 `.exe`** or **macOS `.app.zip`** desktop packages that run real services locally with zero cloud lock-in.

<p align="center">
  <img src="docs/screenshots/overview-light.png" alt="Runcask Light Mode" width="49%">
  <img src="docs/screenshots/overview-dark.png" alt="Runcask Dark Mode" width="49%">
</p>

---

## Key Features

- **Pure Go Stdlib**: Zero third-party Go modules in `go.mod`; self-contained packaging, SHA-256 verification, pure-Go COFF `.syso` resource generation, Ed25519 signed update feeds, and native desktop workbench.
- **Dual-Platform Builder (macOS + Windows x64)**: Build & export installers natively on macOS (Apple Silicon + Intel universal binary) or Windows 10/11 x64 (`bin\studio.exe` + `bin\runcask.exe`).
- **Built-in SHA-256 Runtime Downloader (`runcask deps`)**: Downloads pinned official JRE, MySQL 8.4, PostgreSQL 17, .NET 10, Garnet, Gradle, and JDBC drivers over HTTPS with real-time progress, full directory integrity manifests (`.runcask-manifest.json`), and safe `-backup-corrupt` repair.
- **Dialect-Aware SQL Scanner & Isolated Trial Import**: Distinguishes MySQL 8.4, PostgreSQL 17, H2, and SQLite syntax, detects destructive statements (including constant-true `DELETE` predicates with exact rational arithmetic) and schema conflicts, and trial-imports into an isolated temporary instance.
- **Built-In Safety & Security Boundaries**:
  - Secret & hardcoded-credential audit before export; automatic redaction of connection strings, JVM `-D` / Gradle `-P` / CLI flags, Bearer/Basic tokens, and PEM keys in local diagnostic logs.
  - Owner-only private key protection (POSIX `0600`/`0700` on macOS/Linux, native Win32 protected DACL verification on Windows).
  - Snapshot-bound safe retirement of old builds/installers with pre-move integrity verification and rollback.

---

## Support Matrix

| Dimension | Supported |
|---|---|
| **Builder OS** | macOS 13+ (Apple Silicon & Intel) · Windows 10/11 x64 |
| **Target Installer** | Windows x64 single-file `.exe` · macOS standalone `.app.zip` |
| **Java** | Java 8 / 17 / 21 / 25 · Maven · Gradle (`gradlew` / `gradlew.bat` / portable Gradle 8 & 9) · Executable JAR / WAR · Spring Boot / Quarkus / Micronaut / Java HTTP |
| **Python (v2.0)** | Python 3 · FastAPI · Flask · Django · Python HTTP (`requirements.txt` vendored to `python-deps`, no JRE bundled) |
| **Node.js (v2.0)** | Node.js · Express · NestJS · Next.js · Fastify · Node.js HTTP (npm / pnpm / Yarn & build scripts, no JRE bundled) |
| **Multi-Service** | 1 primary service + up to 8 auxiliary HTTP services via `runcask.json` |
| **Databases** | MySQL 8.4 · PostgreSQL 17 · H2 · SQLite · None |
| **Frontend** | npm / pnpm / Yarn (Vue / Vite / Angular) & static HTML directories |
| **Cache (Optional)** | Local Redis on macOS · Embedded Microsoft Garnet (Redis-compatible) on Windows |

---

## Quick Start

### Download Prebuilt Lite Workbench

Download `Runcask-*-Windows-x64-Lite.zip` (~14 MB) or `Runcask-*-Mac-Lite.zip` (~29 MB) from [GitHub Releases](https://github.com/runcask/runcask/releases), verify the `.sha256` file, and launch:

- **Windows x64**: Unzip and double-click `Runcask-Studio.cmd` (or run `.\bin\runcask.exe deps all` to fetch offline runtimes).
- **macOS**: Unzip, run `xattr -dr com.apple.quarantine ./Runcask` if Gatekeeper prompts on unsigned builds, and open `Runcask.app`.

### Build from Source

Requires **Go 1.25+** and **Python 3** (no CGO or C compiler required on Windows):

**Windows x64 (PowerShell):**

```powershell
.\tools\build-windows.ps1
.\bin\runcask.exe deps jre.zip gradle sqlite
.\bin\runcask.exe doctor -db sqlite -sql seeds/visits.sql examples/gradle-shop
.\bin\studio.exe
```

**macOS:**

```bash
python3 -B tools/check-runtimes.py
bash tools/build-desktop.sh
open Runcask.app
```

---

## Roadmap

- **v1.6.x**: Dual-platform macOS & Windows x64 packaging workbench, native GitHub Actions CI & automated Releases, Windows Explorer folder picker, live download progress. ✅
- **v1.7.0**: Export standalone macOS `.app.zip` bundles from both macOS and Windows workbenches with pure-Go ICNS generation & macOS receiver mode. ✅
- **v2.0.0**: Polyglot expansion beyond Java—native detection, build, audit, local preview, SQLite/MySQL/PostgreSQL orchestration, and JRE-free Windows/macOS packaging for Python and Node.js backend/fullstack projects. ✅

---

## License

MIT License — see [LICENSE](LICENSE) and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
