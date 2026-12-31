# Changelog

All notable changes to **Runcask** are documented in this file.

## v2.0.2 (2026-12-31)

- Fixed PostgreSQL initialization, trial import and migration for Python and Node.js with the bundled server. SQLite initialization supports Node's built-in driver.
- Corrected entrypoint detection and local workspace dependencies for npm, pnpm and Yarn. Excluded local database files, package manager credentials and machine-specific installation records from new builds.
- Added native dependency warnings and corrected runtime and database names in build reports.
- Verified macOS export payloads against their manifests, preserved helper permissions and validated Java compatibility. Fixed Lite workbench updates and separated Mac application updates from workbench updates.
- Added staged runtime repairs with rollback, macOS PostgreSQL provisioning and checks for broken Gradle installs.
- Limited distributed examples to the intended source files and corrected demo visit counts.
- Fixed first-use output paths, project titles from Windows folders, and Python and Node.js startup diagnostics.
- Honored npm shrinkwrap and optional dependencies, and rejected Next.js packages missing production output.

## v2.0.1 (2026-12-31)

- **Strict `StartArgs` Whitelist Validation**: Enforced exact structured launch argument verification (`detect.ValidatePolyglotStart`) across both bundle verification (`build.CheckSettings`) and runtime execution (`probe.startPython` / `startNode`), blocking tampered manifests containing arbitrary interpreter flags (`-c`, `-e`, `--eval`, `-r`, etc.).
- **pnpm Node.js Dependency Materialization**: Fixed `copyPolyglotTree` so directory symlinks inside `node_modules` (as used by `pnpm`) are safely materialized into regular files with confinement and cycle protection instead of being silently dropped.
- **macOS `.app.zip` Orphan Retirement**: Added `release.MacOSPackageProduct` and integrated orphaned `*-macOS.zip` archives into Studio's snapshot-bound retirement flow with full `.sha256` verification.
- **Multi-Service & Polyglot Edge Cases**:
  - `InspectService` / `runcask.json` now explicitly rejects non-Java auxiliary services at scan time instead of failing late during JAR assembly.
  - Comment-stripped Python dependency/framework detection prevents comments in `requirements.txt` or `.py` files from misclassifying frameworks; `sanitizeBundleTree` now removes only top-level pip script directories (`bin`/`Scripts`) without touching nested package modules named `bin`.
  - Excluded `Frontend` subtree when `Backend == "."` so fullstack Python/Node repos do not duplicate frontend source inside backend bundles.
- **Packaging & Studio Polish**: Bundled `examples/python-http` and `examples/node-http` in both Mac and Windows release ZIPs, mapped `Python 3` and `Node.js` for macOS one-click install, checked `psql` for non-Java PostgreSQL projects, and fixed `templatePreview` runtime display for Python/Node builtin templates.

## v2.0.0 (2026-12-31)

- **Polyglot Support — Python & Node.js Backend / Fullstack Projects**:
  - **Detection (`internal/detect/polyglot.go`)**: Automatically recognizes Python (`FastAPI`, `Flask`, `Django`, generic Python HTTP) and Node.js (`Express`, `NestJS`, `Next.js`, `Fastify`, generic Node.js HTTP) projects while cleanly separating static frontends (`Vite` / `Vue` / `React` / `Angular`) so Java + frontend fullstack repos never conflict.
  - **Clean Builds & Security Audit (`internal/build/polyglot.go`, `internal/audit/scan.go`)**: Packages clean `python-app/` (+ `python-deps/` via `pip --target --no-compile` when `requirements.txt` has third-party packages) and `node-app/` (with optional npm/pnpm/Yarn install, build script, and symlink-free production `node_modules`), auditing `.py`/`.js`/`.ts`/`.cjs` source code and blocking private keys or hardcoded secrets.
  - **Zero-Java Runtime Execution (`internal/probe/polyglot.go`)**: Runs Python & Node.js apps behind Runcask's loopback reverse proxy with standardized environment variables (`PORT`, `HOST=127.0.0.1`, `RUNCASK_DATA_DIR`, `SQLITE_PATH`, `DATABASE_URL`, `DB_*`, `REDIS_*`), native SQLite & PostgreSQL (`psql`) initialization/migration/trial-SQL without requiring Java or JDBC drivers, and full backup/restore lifecycle support.
  - **JRE-Free Dual-Target Packaging**: Both Windows `.exe` (`PublishWithSigning` / `UnpackOptionalJavaContext`) and macOS `.app.zip` (`PublishMacOS`) skip embedding JRE for Python and Node.js bundles, dramatically reducing installer size.
  - **Studio UI, CLI & Built-in Examples**: Updated Workbench UI, templates, `runcask scan`, and `runcask doctor` for Python/Node.js, and added zero-dependency runnable examples in `examples/python-http/` and `examples/node-http/`.

## v1.7.0 (2026-12-31)

- **Dual-Target Export (Windows `.exe` + macOS `.app.zip`)**: Both macOS and Windows workbenches can now export standalone macOS `.app.zip` bundles (`pack -target macos` or Studio's 「导出 macOS 应用」button) alongside Windows x64 single-file `.exe` installers.
- **Pure-Go macOS `.app` & `.icns` Packager (`internal/release/macos.go`, `internal/artwork/ICNS`)**: Generates standards-compliant macOS `.app` bundles (`Info.plist`, custom or vector `Runcask.icns`, validated Mach-O launcher with `0755` ZIP permissions, audited `app/` payload, optional embedded macOS JRE, and `.sha256` checksum) purely in Go stdlib—verified on both macOS and Windows CI runners.
- **macOS Receiver Mode (`desktop`)**: Exported `.app` bundles auto-detect `Contents/Resources/app/manifest.json`, store persistent data cleanly in `~/Library/Application Support/Runcask-Apps/<project-id>`, auto-discover bundled or local macOS JRE/DB/Redis, and start the app automatically.
- **Windows Cross-Compilation of macOS Launcher**: `tools/build-windows.ps1` cross-compiles `bin/studio-darwin-arm64` and `tools/win-release.py` bundles it so Windows workbenches can export macOS `.app.zip` packages out of the box.

## v1.6.1 (2026-12-31)

- **Native Dual-Platform CI & Automated Releases**: Added GitHub Actions workflows (`.github/workflows/ci.yml` & `.github/workflows/release.yml`) running tests, static checks, clean builds, and portable Lite packaging on both `macos-latest` and `windows-latest`.
- **Real-Time Download Progress**: Added throttled MiB / percentage / transfer speed progress reporting in `internal/runtimefetch` for both `runcask deps` CLI and Studio UI.
- **Modern Windows Explorer Folder Picker**: Replaced legacy `FolderBrowserDialog` tree dialog with native COM `IFileOpenDialog` (`FOS_PICKFOLDERS`) on Windows, with automatic fallback.
- **Open-Source Documentation**: Added English documentation (`README.en.md`), `CHANGELOG.md`, CI status badge, and updated GitHub repository metadata.

## v1.6.0 (2026-12-31)

- **Windows x64 Packaging Workbench**: Enabled full `builder` mode on Windows x64 via directory-identity detection (`app/manifest.json`), isolated `%LOCALAPPDATA%\Runcask-Studio` data root, native Windows tray/explorer/Recycle Bin integration, and portable Windows MySQL 8.4 / Garnet + .NET 10 / PostgreSQL 17 local preview.
- **Pure-Go Runtime Downloader & Manifest Verification (`runcask deps`)**: Zero-dependency HTTPS + SHA-256 downloader with full unpacked directory `.runcask-manifest.json` verification (detecting missing DLLs, 0-byte binaries, and in-place tampering) and safe `-backup-corrupt` repair.
- **Pure-Go Windows `.syso` Resource Generator**: Eliminated external `clang` dependency so `tools/build-windows.ps1` builds verified icon & PerMonitorV2 manifests cleanly on fresh Windows source checkouts.
- **Windows Security & Rollback Hardening**:
  - Replaced Unix `0077` permission bit checks with native Win32 DACL owner-only ACL verification for publisher keys and signing files.
  - Fixed non-reversible Windows Recycle Bin retirement order (commits catalog while staging folder is locally restorable, rolling back both files and catalog on failure).
- **Unified Gradle Wrapper Platform Detection**: Standardized `gradlew` vs `gradlew.bat` detection across scan, `runcask doctor`, Studio UI, and build execution.
- **Lite Distribution Packaging**: Added `--lite` flag to `tools/mac-release.py` and `tools/win-release.py`.

## v1.5.6 (2026-12-30)

- **Manifest-Driven macOS Updater & 1.5.4 Compatibility Bridge**: Replaced hardcoded file list with `distribution.json`-driven swap/rollback and `--compat-154` transitional package support.
- **Windows Migration Recovery Integrity**: Independently verifies `current` and `backups` digests on interrupted migration recovery.
- **Exact Rational SQL Expression Evaluator**: Replaced `float64` with dialect-aware `math/big.Rat` arithmetic, fixed unclosed-parenthesis panic, and added fuzz tests (`FuzzSQLDestructiveDetection`).
- **Corrupt Runtime Backup & Redownload**: Added `--backup-corrupt` / `P2A_BACKUP_CORRUPT=1` and Studio corruption state reporting.
- **Resilient Manifest Registry & Update Preference Inheritance**: Fixed nil-map panic on `null` `known-manifests.json` and multi-directory macOS update preference drift.

## v1.5.5 (2026-12-29)

- Rebranded to **Runcask** with deep teal (`#10695C`) brand identity and full legacy `Project2App` backward compatibility (no-DB state digests, Windows data migration, legacy EXE unpacker, transitional update feed signatures).
- Added `runcask doctor` environment diagnostics and `tools/windows-deps.sh`.
