<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/wordmark-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/brand/wordmark.svg">
    <img src="docs/brand/wordmark.svg" alt="Runcask" height="56">
  </picture>
</p>

<p align="center">
  <b>简体中文</b> | <a href="README.en.md">English</a> | <a href="CHANGELOG.md">更新日志</a>
</p>

> **把本地 Java / Python / Node.js 后端及全栈项目，在 macOS 或 Windows 上一键打包成可独立运行、数据留存本机的 Windows x64 `.exe` 与 macOS `.app.zip` 桌面安装包。**

[![CI](https://github.com/runcask/runcask/actions/workflows/ci.yml/badge.svg)](https://github.com/runcask/runcask/actions/workflows/ci.yml)
[![Version](https://img.shields.io/badge/version-2.0.0-18181b.svg)](CHANGELOG.md)
[![Go](https://img.shields.io/badge/Go-1.25%2B%20stdlib%20only-00add8.svg)](#从源码构建)
[![Platform](https://img.shields.io/badge/Builder-macOS%20%26%20Windows%20x64-333333.svg)](#当前状态与适用范围)
[![Target](https://img.shields.io/badge/Target-Windows%20x64%20%26%20macOS-0078d4.svg)](#当前状态与适用范围)
[![License](https://img.shields.io/badge/License-MIT-10695c.svg)](LICENSE)

Runcask 是一个**零外部 Go 依赖（纯 Go 标准库 + 原生桌面壳/托盘）**的跨平台打包工作台与命令行工具链。无论在 **macOS** 还是 **Windows x64** 上，它都能自动扫描、构建、审计并封装 **Java（Maven / Gradle / 可执行 JAR & WAR）、Python（FastAPI / Flask / Django / HTTP）与 Node.js（Express / NestJS / Next.js / Fastify / HTTP）** 项目，按需内嵌精简运行库（JRE、MySQL 8.4 / PostgreSQL 17 / H2 / SQLite、Garnet 缓存），一键导出 **Windows x64 单文件 `.exe` 安装包** 或 **macOS 独立 `.app.zip` 应用包**，启动后在接收方本机运行真实服务并将数据持久化在本地。

<p align="center">
  <img src="docs/screenshots/overview-light.png" alt="Runcask 亮色外观" width="49%">
  <img src="docs/screenshots/overview-dark.png" alt="Runcask 深色外观" width="49%">
</p>

<details>
<summary>查看更多界面截图（打包向导 · 构建与打包）</summary>
<p align="center">
  <img src="docs/screenshots/wizard-light.png" alt="5 步打包向导" width="49%">
  <img src="docs/screenshots/pack-light.png" alt="构建与打包" width="49%">
</p>
</details>

---

## 核心特性

- **零外部 Go 依赖**：`go.mod` 仅使用 Go 标准库，所有构建、校验、压缩、签名、进程编排与本地 Web 工作台均自包含。
- **开箱即用的 5 步打包向导**：支持拖入项目文件夹或可执行 `.jar` / `.war`，自动探测构建工具、框架、启动模块、前端产物目录与数据库驱动，支持可复用的项目配置模板与 `⌘K` / `Ctrl+K` 全局命令面板。
- **方言感知的 SQL 预览与隔离试导入**：支持 MySQL 8.4、PostgreSQL 17、H2、SQLite 词法区分，自动检测删表风险、建库/切库冲突与编号增量迁移（`V2__*.sql`），可在临时数据库中试导入并列出建表结果，绝不触碰已有数据。
- **按需精简运行库与内容复用**：仅打包项目真正用到的运行库，支持前端/后端按内容哈希增量复用，打包前自动估算目标体积与磁盘峰值空间。
- **数据冷备份、一致性校验与中断找回**：内置应用实例冷备份、SHA-256 校验、兼容性检查与恢复中断自动找回机制。
- **安全与隐私边界内置**：
  - **交付资源敏感信息审计**：源码预检 + 导出前自动阻断硬编码口令、私钥与生产连接串。
  - **脱敏本机诊断日志**：构建/启动失败时保存 `0600` 权限的 `studio/last-diagnostic.log`，保留头 128 KiB + 尾 384 KiB，自动脱敏连接串、JVM `-D` / Gradle `-P` / CLI 参数、Bearer/Basic 凭据与 PEM 私钥。
  - **Ed25519 签名更新渠道**：支持本地生成发布密钥与签名更新清单，客户端更新前多重核验版本、SHA-256 与数据库迁移兼容性。
  - **快照绑定的安全旧版本清理**：服务端绑定文件、`.sha256` 及配套 HTML 报告的完整快照编号，清理前重扫目录并在暂存区二次校验，发现新增、替换或校验异常自动中止并回滚。

---

## 支持矩阵

| 维度 | 支持范围 |
|---|---|
| **Java 工程** | Java 8 / 17 / 21 / 25 · Maven / Gradle（含 Wrapper）/ 可执行 JAR & WAR · Spring Boot / Quarkus / Micronaut / Java HTTP |
| **Python 工程（v2.0 新增）** | Python 3 · FastAPI / Flask / Django / 通用 Python HTTP（自动打包 `requirements.txt` 依赖至 `python-deps`，免携带 JRE） |
| **Node.js 工程（v2.0 新增）** | Node.js · Express / NestJS / Next.js / Fastify / 通用 Node.js HTTP（支持 npm / pnpm / Yarn 及构建脚本，免携带 JRE） |
| **多服务编排** | 1 个主服务 + 最多 8 个无状态辅助 HTTP 服务（`runcask.json` 声明路由前缀、健康检查与依赖顺序） |
| **数据库** | 独立 MySQL 8.4、独立 PostgreSQL 17、嵌入式 H2（Java）、嵌入式 SQLite、无数据库 |
| **前端打包** | npm / pnpm / Yarn（Vue / Vite / Angular 及纯静态页面目录） |
| **缓存（可选）** | macOS 预览使用本机 Redis；Windows 安装包内置 Microsoft Garnet（Redis 协议兼容） |
| **双端构建与双目标导出** | macOS & Windows x64 构建工作台 · 导出 Windows x64 `.exe` 与 macOS `.app.zip` |

---

## 当前状态与适用范围

- **版本**：`v2.0.0`（支持 **Java / Python / Node.js 多语言项目**、**macOS + Windows x64 双向构建** 与 **Windows `.exe` + macOS `.app.zip` 双目标导出**）
- **双端打包工作台（macOS + Windows x64）**：
  - **macOS 构建端**：已在 Apple Silicon macOS 完成端到端构建、试导入、WebKit 工作台全流程、并发竞争检测与真实旧版在线升级验证（同时编译 Apple Silicon 与 Intel 双架构通用二进制）。
  - **Windows x64 构建端（v1.6.0 新增）**：现在可以直接在 Windows 10/11 上原生构建并打开打包工作台（`.\tools\build-windows.ps1` 后运行 `bin\studio.exe`，或解压 `Runcask-1.6.0-Windows-x64.zip` 双击 `Runcask-Studio.cmd`），通过内置纯 Go 下载器（`bin\runcask.exe deps` 或界面一键配置）下载校验离线运行库、在 Windows 本机预览/试导入并导出单文件 `.exe` 安装包；工作台自动按是否存在 `app/manifest.json` 区分「打包工作台（`%LOCALAPPDATA%\Runcask-Studio`）」与「已安装应用接收端（`%LOCALAPPDATA%\Runcask\<项目ID>`）」。Windows 打包端与接收端均待在真实 Windows 10/11 电脑完成实机验收（验收清单见 [docs/WINDOWS_QA.md](docs/WINDOWS_QA.md)）。
  - **下一阶段路线图（v1.7.0 规划）**：支持从 macOS / Windows 导出面向 macOS 接收端的独立应用安装包。
- **从旧版升级与迁移**：
  - **改名前 `Project2App` 用户**：请完成一次性手动过渡——Windows 接收端直接运行新版 Runcask `.exe` 安装包自动备份并迁移旧数据至 `%LOCALAPPDATA%\Runcask\<项目ID>`；macOS 完整解压 `Runcask-1.6.0-Mac.zip` 打开 `Runcask.app`（自动沿用原数据目录中的项目清单、运行库和密钥，如需保留旧构建与导出包请复制旧目录 `local/exports/`）。
  - **`Runcask 1.5.4` Mac 用户**：由于 1.5.4 更新器使用固定 17 项文件清单（未包含后续新增的 `tools/windows-deps.sh`），无法直接在线自动升级到标准 `1.5.5+` 分发包；请手动解压 `Runcask-1.6.0-Mac.zip` 替换，或使用发布方通过 `python3 -B tools/mac-release.py --compat-154` 生成的 1.5.4 兼容过渡包（需单独使用如 `update-mac-compat154.json` 清单，与面向 `1.5.5+` 的 `update-mac.json` 分开）自动升级。
  - **`Runcask 1.5.5+` 用户**：Mac 1.5.5+ 客户端可直接在线自动升级至标准 `Runcask-1.6.0-Mac.zip`；Windows 接收端 Runcask 1.5.4+ 客户端支持直接在线自动更新。
- **系统签名说明**：默认构建使用本地签名（未提交 Apple 公证 / 未做 Windows 代码签名），换机首次运行可能触发 Gatekeeper 或 Windows SmartScreen 提示；正式分发可通过环境变量配置代码签名与公证参数（详见 [PORTABLE.md](PORTABLE.md#发布前检查)）。

---

## 快速开始

### 环境要求（从源码构建）

- **macOS**：macOS 13+（带 Xcode Command Line Tools：`swiftc`、`codesign`、`lipo`）、Go 1.25+、Python 3
- **Windows x64**：Windows 10 / 11 x64、Go 1.25+（无需 CGO 或 C 编译器；内置纯 Go 下载器，无需 Bash）

### 1A. 在 Windows x64 上构建并启动打包工作台

```powershell
# 1. 编译全套 Windows x64 工具链（bin\runcask.exe / pack.exe / studio.exe / setup-stub.exe）
.\tools\build-windows.ps1

# 2. 使用内置纯 Go 下载器准备离线运行库（自动校验 SHA-256，无需 Bash）
.\bin\runcask.exe deps jre.zip gradle sqlite
.\bin\runcask.exe doctor -db sqlite -sql seeds/visits.sql examples/gradle-shop

# 3. 启动图形打包工作台（自动进入打包模式，数据独立保存在 %LOCALAPPDATA%\Runcask-Studio）
.\bin\studio.exe
```

命令行快速打包示例（PowerShell）：

```powershell
New-Item -ItemType Directory -Force -Path local\exports | Out-Null
.\bin\runcask.exe build -offline -db sqlite -sql seeds/visits.sql -out local\counter examples\gradle-shop
.\bin\pack.exe -bundle local\counter -id p-677261646c653137 -title 本地计数器 -version 1.0.0 -dest local\exports\Counter.exe
```

### 1B. 在 macOS 上校验清单并构建桌面工作台与全部 CLI

```bash
# 核对 25 项第三方运行库与组件 SHA-256 清单
python3 -B tools/check-runtimes.py

# 运行全量单元测试与核心模块并发竞争检测
go vet ./...
GOOS=windows GOARCH=amd64 go vet ./...
go test -count=1 ./...
go test -race -count=1 ./cmd/studio ./internal/build ./internal/detect ./internal/probe ./internal/update ./internal/disk ./internal/audit ./internal/jvm ./internal/release

# 编译 macOS 通用二进制、Runcask.app 与 Windows x64 启动器/安装器
bash tools/build-desktop.sh
```

构建完成后，双击根目录的 `Runcask.app`（或运行 `./Runcask.command`）即可启动本机工作台。

### 2. 试用内置示例工程

仓库 [examples/](examples) 目录自带 6 个可直接构建的示例工程：

- [examples/gradle-shop](examples/gradle-shop)：带持久化计数器的 Gradle + Java HTTP 示例（支持 H2 / SQLite / PostgreSQL 17）
- [examples/service-group](examples/service-group)：三服务联动示例（`portal -> stock -> prices`，使用 `runcask.json`）
- [examples/mini-java](examples/mini-java)：Spring Boot 最小示例
- [examples/http8](examples/http8)：Java 8 普通 HTTP 示例
- [examples/micronaut17](examples/micronaut17)：Micronaut + Java 17 示例
- [examples/quarkus21](examples/quarkus21)：Quarkus + Java 21 示例

命令行快速构建示例（全新克隆环境可直接执行）：

```bash
# 1. 准备示例所需的便携构建工具与 Windows JRE 17 离线运行库（均校验 SHA-256）
bash tools/portable.sh gradle
bash tools/portable.sh sqlite
bash tools/windows-deps.sh jre.zip

# 2. 构建前检查环境与离线运行库是否齐备
bin/runcask doctor -db sqlite -sql seeds/visits.sql examples/gradle-shop

# 3. 构建并打包单文件 Windows x64 安装包
mkdir -p local/exports
bin/runcask build -offline -db sqlite -sql seeds/visits.sql -out local/counter examples/gradle-shop
bin/pack -bundle local/counter -id p-677261646c653137 -title 本地计数器 -version 1.0.0 -dest local/exports/Counter.exe
```

### 3. 生成独立 Mac 分发包与端到端烟雾测试

```bash
# 准备全部 4 项 Windows 离线运行库（JRE 17 / MySQL 8.4 / .NET / Garnet）
bash tools/windows-deps.sh all
bin/runcask doctor -full

# 本地临时签名 Mac 分发包与 Windows x64 便携打包工作台
python3 -B tools/mac-release.py --local local/exports/Runcask-1.6.0-Mac.zip
python3 -B tools/win-release.py local/exports/Runcask-1.6.0-Windows-x64.zip

# 使用 WebKit 自动走完向导、SQL 预览、打包、校验与服务启停验证
python3 -B tools/ui-smoke.py local/exports/Runcask-1.6.0-Mac.zip
```

---

## 目录结构

```text
Runcask/
├── cmd/
│   ├── builder/       # runcask CLI（scan / build / verify / report）
│   ├── pack/          # pack CLI（打包 Windows .exe / 生成 Ed25519 更新清单）
│   ├── setup/         # Windows 自解压图形安装器（setup-stub.exe）
│   ├── studio/        # 本机桌面工作台服务端与内嵌 Web UI（studio / studio.exe）
│   └── runtimecheck/  # Windows 试解压与运行库自检辅助工具
├── desktop/mac/       # macOS 原生 Swift WKWebView 桌面壳与 Info.plist
├── internal/
│   ├── artwork/       # ICO / 图标生成与校验
│   ├── audit/         # 源码与构建产物敏感信息审计
│   ├── build/         # 源码隔离拷贝、增量复用、构建诊断与脱敏日志
│   ├── detect/        # 项目/框架/多服务探测与方言感知 SQL 解析器
│   ├── disk/          # 跨平台文件锁与原子替换
│   ├── jvm/           # JDK / Gradle / JDBC 驱动定位与摘要校验
│   ├── probe/         # 本机服务编排、MySQL/PG/H2/SQLite 初始化与冷备份恢复
│   ├── release/       # Windows 安装包封装、无损压缩与代码签名
│   └── update/        # Ed25519 签名更新发布与客户端安全更新
├── examples/          # 6 个可运行的公开示例工程
├── tools/             # 构建脚本、运行库 SHA-256 清单、便携下载器与 WebKit 冒烟测试
├── docs/              # 界面截图与 Windows 实机验收清单
├── PORTABLE.md        # 完整使用、备份、迁移与更新发布指南
├── Java.md            # 通用 Java 工程适配与排错说明
└── THIRD_PARTY_NOTICES.md
```

---

## 安全模型与边界

- **仅构建可信源码**：`scan` 始终只读、不执行项目代码；`build` 会在隔离副本中调用项目自身的 Maven / Gradle / npm 构建脚本，并以当前用户权限运行，**请仅对可信源码、插件、JAR 和 SQL 执行构建或试导入**。
- **严格隔离本机控制面**：工作台仅监听 `127.0.0.1` 随机端口，采用一次性启动票据、SameSite=Strict Cookie、CSRF Nonce 与严格 CSP（`default-src 'none'`）。
- **凭据不写入公开清单**：数据库实例凭据在 macOS 使用独立本地密钥文件保护，在 Windows 使用当前账户 DPAPI；导出前自动执行敏感信息检查，但仍请人工复核业务初始化数据并做好脱敏。

---

## 文档导航

- [完整使用与发布指南（PORTABLE.md）](PORTABLE.md)
- [通用 Java 工程适配说明（Java.md）](Java.md)
- [Windows x64 实机验收清单（docs/WINDOWS_QA.md）](docs/WINDOWS_QA.md)
- [第三方运行库许可声明（THIRD_PARTY_NOTICES.md）](THIRD_PARTY_NOTICES.md)

## License

Runcask 源码采用 [MIT License](LICENSE) 开源。按需下载或随安装包分发的第三方运行库（如 Eclipse Temurin、MySQL 8.4、PostgreSQL 17、Microsoft Garnet 等）各自适用其上游协议，详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
