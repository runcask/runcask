# Runcask 2.0.2 试用指南

工作台现已同时支持 **macOS（Apple 芯片 / Intel 通用二进制，macOS 13+）** 与 **Windows 10/11 x64** 作为打包构建端，均可将可信 **Java、Python 与 Node.js** 项目构建并打包成 **Windows x64 单文件 `.exe` 安装包** 或 **macOS 独立 `.app.zip` 应用包**。接收方安装启动后在本机运行真实服务，数据库写入留在接收方电脑上。Python 与 Node.js 导出包不再携带冗余 JRE。

## 第一次使用

完整解压后打开 [Runcask.app](Runcask.app)，保留旁边的 bin、tools、Windows-C2C 和 examples。Mac 和 Windows 分发包都附带四个示例（gradle-shop、service-group、python-http、node-http）。Lite 版按需下载运行库，完整包附带四个 Windows 离线组件。分发包不含 C2C 业务工程、个人数据库、历史版本和签名证书。首次使用可点「导入项目」选择工程，或点「试用计数器」自动填入示例目录、H2 和初始化脚本，核对后按向导构建。要添加另一个项目，点左侧项目名称旁的「＋」。每个项目单独保存数据。下文另有手动配置 SQLite 的步骤。

### Python 与 Node.js 项目

先试 `examples/python-http` 或 `examples/node-http`。构建电脑和接收电脑都需要对应的 Python 3 或 Node.js。工具按项目收集依赖，导出的应用不会附带 Python、Node.js 或多余的 JRE。可以用 `RUNCASK_PYTHON`、`RUNCASK_NODE` 指向可执行文件的绝对路径。

在解压后的 Mac 工作台根目录运行下面的命令。Windows PowerShell 请将 `bin/runcask` 和 `bin/pack` 换成 `.\bin\runcask.exe` 和 `.\bin\pack.exe`。每次使用新的输出路径。示例项目标识只用于试用，正式项目请另选固定标识。

```bash
bin/runcask build -offline -db sqlite -sql seeds/visits.sql -health /health -out local/py-demo examples/python-http
bin/pack -target windows -bundle local/py-demo -id p-707974686f6e3031 -title PyDemo -version 1.0.0 -dest local/exports/PyDemo.exe
bin/runcask build -offline -db none -health /health -out local/node-demo examples/node-http
bin/pack -target macos -bundle local/node-demo -id p-6e6f646564656d6f -title NodeDemo -version 1.0.0 -dest local/exports/NodeDemo-macOS.zip
```

- Python 依赖请写入 `requirements.txt`。仅有 `pyproject.toml` 或 `Pipfile` 时，请先导出依赖。离线安装前将匹配当前解释器的 wheel 放在本机目录，用 `PIP_FIND_LINKS` 指向它。FastAPI 启动需要 Uvicorn。Flask 支持模块顶层应用和常规 `create_app` 工厂。
- Node.js 通过锁文件选择 npm、pnpm 或 Yarn。支持 npm 的 `package-lock.json` 和 `npm-shrinkwrap.json`。工具会运行构建脚本，随后用 Node 直接启动入口文件。使用 `next start` 时，请在 `scripts.build` 中调用 `next build` 生成生产版本。请用 `-module` 指定无法自动识别的入口。依赖 shell 命令串、特殊启动参数、外部工作区或自定义加载器的项目需要先调整启动方式。
- 使用 Node.js 工作区时，请选择同时包含入口、锁文件和各子包的后端目录。构建会把内部依赖链接替换成实际文件，过滤安装器的本机路径记录。请先将目录外的本地包移入项目。若提示子包循环引用，请调整依赖关系后再构建。
- 服务读取 `HOST`、`PORT` 并监听分配的本机地址。推荐提供无副作用的 `/health` 并设置 `-health /health`。默认检查可能会访问首页。持久化文件写入 `RUNCASK_DATA_DIR`，上传写入 `RUNCASK_UPLOAD_DIR`。请勿向程序目录写入数据库、缓存或上传文件。
- SQLite 使用 `SQLITE_PATH`。Node 项目的 SQLite 初始化优先使用 `node:sqlite`，不可用时需要 Python 3 或 sqlite3。MySQL 和 PostgreSQL 使用 `DATABASE_URL` 或 `DB_HOST`、`DB_PORT`、`DB_NAME`、`DB_USER`、`DB_PASSWORD`。Redis 使用 `REDIS_URL`。这些参数只在选择相应组件后注入。不要把连接字符串或凭据写进日志。
- Python 和 Node 项目可直接向 Runcask 管理的 PostgreSQL 17 实例导入普通 SQL，无需 Java、JDBC 驱动或 psql 命令行工具。Mac 使用 `bin/runcask deps postgresql` 准备组件。确认运行库损坏后可用 `bin/runcask deps -backup-corrupt postgresql` 备份并重装。
- 构建报告出现 `NATIVE_MODULES` 时，请核对接收方系统、CPU 架构和解释器版本。建议在相同环境重新构建并试运行。能生成另一平台的安装包不代表已转换二进制依赖。发布前请人工检查配置、初始化数据和项目脚本。

### 接收电脑需要准备什么

Windows 的 Java 安装包会携带相应 JRE。Mac 的 Java 应用默认使用接收电脑的 Java。在 Mac 上选完整运行库，或给 `bin/pack -target macos` 指定 `-mac-jre`，可以内嵌架构匹配的 Mac Java。使用 MySQL、Redis 或 PostgreSQL 的 Mac 应用还需在接收电脑准备对应服务程序。Mac 应用包与 Mac 工作台使用不同的更新方式，独立应用换版请保留原项目 ID 并手动更换应用。

### 从首页继续上一次工作

按 ⌘K 或 Ctrl K，输入页面名或项目名。用上下键选择，回车打开，Esc 关闭。运行或打包中请等任务结束后再切换项目。

首页的「构建配置」里可以点「构建工具」「环境检查」或「当前构建」进入对应页面。「环境检查」的数字表示已找到路径的数量，实际兼容性要通过构建和试运行确认。「最近导出」显示这个项目上次记录的文件。定位前请留意日期，修改源码后要重新构建才能得到新的安装包。

若提示构建文件缺失，请先确认构建目录是否被移动。补回原目录后，在「环境检查」点「重新检查」。若没有原文件，可从可信源码重新构建，原项目记录和数据会保留。Mac 完整分发包不含 C2C 内置演示。

### 如何选择首页与数据库

只有接口的项目也能运行。没有静态首页、且能识别出单个适用的 Spring GET 接口时，工具会建议直接打开该路径，例如 `/greeting`。多个入口时请核对候选项，Quarkus 也可选择识别出的路径。需要参数、登录或动态路径时，请手动填入可访问的本地路径。手动设置优先。

工具尝试根据运行时驱动识别数据库。检测到多种驱动时请明确选择。独立 H2 文件库搭配 Spring JPA，且未识别到迁移框架、初始化 SQL 或显式建表策略时，会提示并使用 Hibernate 的 `update` 策略保留演示数据。这可能修改表结构，请用独立演示数据试运行。自定义配置、外部迁移和业务启动清理逻辑仍需自行核对。

### 项目配置模板

在向导第一步或项目管理中展开「项目配置模板」。选择内置模板或以前保存的模板，核对摘要后点「应用到表单」。这会替换表单里的构建选项、数据库、缓存和品牌设置。请检查实际工程目录、Java 版本和 SQL 顺序，保存后才会修改项目。

点「另存模板」可保存当前表单。已有模板可更新或删除，之前创建的项目保持原样。模板只保存在本机工作台中，不会随 EXE 发出。项目内的 SQL 绝对路径会转换成相对路径，项目外的文件请先自行整理。模板不携带项目编号、名称、版本、源码位置、图标路径、联网许可、更新源、证书或数据。

在另一台电脑复用配置时，展开「跨电脑复制或导入模板」，点「生成模板文本」。核对品牌文案、相对路径和数据库名，确认可以分享后点「复制文本」。在另一台电脑的相同位置粘贴文本，点「导入为新模板」。重名时请修改文本中 Name 的值再导入。模板最大 32 KiB。导入只会新增本机模板，应用到表单后还需保存项目。只使用可信模板。

### 先试能记住数字的应用

1. 选择 [examples/gradle-shop](examples/gradle-shop)，名称可填「本地计数器」。先使用默认 Java 17。
2. 检查构建和运行环境。如有缺项，点「自动配置缺失工具」，核对后确认。未配置 Homebrew 时可自行提供 JDK 17。
3. 数据库选 SQLite，在初始化脚本框填写 `seeds/visits.sql`。点「保存数据库设置并检查驱动」。如有缺项，到本页下方配置。点「临时试导入」，看到 visits 表再继续。要试 H2，请另加一个项目，选择 H2 并使用相同脚本。
4. 可选填图标和欢迎语。最后点「构建并导出」。在「最近导出」中能定位 EXE 并校验文件。
5. 回到首页启动应用，进入后点「计数加一」。停止应用并重新启动，再点一次，数字会继续增加。也可以向应用的 `/visit` 发送 POST 请求。若首次启动时漏填了 SQL，补填、重建后请新建项目或先备份再重置演示数据。

首次启动时执行初始化脚本。已有数据库可按下方规则追加迁移，试导入使用临时目录。可在应用停止后备份或恢复。每个演示项目应使用独立标识。请先检查脚本里的业务数据并脱敏。

| 选择 | 适用情况 |
|---|---|
| 独立 MySQL 8.4 | C2C 等 MySQL 项目。可按需携带缓存。 |
| PostgreSQL 17 | 在独立数据目录启动本机服务，以普通应用角色运行脚本。 |
| SQLite | 单机文件数据库，普通 HTTP 应用可通过 DB_URL 连接。 |
| H2 | Java 文件数据库，使用 Java 17、21 或 25。 |
| 不使用数据库 | 无数据依赖的独立服务，清空库名与脚本。 |

项目应接受工作台提供的连接参数。普通 Java 使用 `DB_URL`、`DB_USERNAME`、`DB_PASSWORD`。PostgreSQL、H2 和 SQLite 按需携带经过摘要校验的 JDBC 驱动。请使用相应引擎的 SQL 语法。工具不会自动转换 MySQL 脚本，不负责迁移已有数据库或管理 Oracle、SQL Server。

### 试用 PostgreSQL

选择 [examples/gradle-shop](examples/gradle-shop) 并新建独立项目，选择内置模板「Gradle 计数器 · PostgreSQL」，点「应用到表单」。它会选择普通 HTTP 框架、PostgreSQL 17 和脚本 `seeds/visits.sql`。保存数据库设置后按提示配置缺项。首次会下载校验过的 PostgreSQL 17.12 Mac 运行库、Windows x64 压缩包和 JDBC 42.7.15。点「临时试导入」后应出现 visits 表，运行时可用计数器验证持久化。命令行也可操作。

```bash
bash tools/portable.sh gradle
bash tools/portable.sh postgresql
mkdir -p local/exports
bin/runcask build -offline -db postgresql -sql seeds/visits.sql -out local/pg-counter examples/gradle-shop
bin/pack -bundle local/pg-counter -id p-706f737467726573 -title PG计数器 -version 1.6.0 -dest local/exports/PG.exe
```

可识别常见 PostgreSQL JDBC 地址与构建依赖。服务只监听 127.0.0.1，端口动态分配，与系统数据库分离。库名请使用字母开头的英文、数字、下划线或横线，最多 63 个字符。准备支持 JDBC 执行的 UTF-8 SQL，去掉建库、切换库、psql 反斜杠命令、COPY FROM STDIN 和需要超级用户的操作。数据表默认建在 public。现有业务代码须接受注入的数据源。Windows 新安装包已包含解压后的 PostgreSQL 运行库，安装时无需外部 tar。请用普通账户启动。从 1.4 系列或更早版本首次升级 PostgreSQL 项目时，请直接运行新版安装包，旧更新程序依赖原归档格式。本批未做 Windows 实机测试。

### 找回工作台项目设置

保存设置后，工作台会在本机 studio 目录中生成带摘要的 projects.recovery.json，包含项目清单、构建和导出记录及配置模板。它不包含项目源码、数据库或签名私钥。请像保护原清单一样保护此文件。清单缺失或无法解析时，核对界面上副本的时间、数量和当前项目，点「从配置副本恢复」。损坏文件会另存为 projects-damaged- 开头的 JSON。若两份文件都异常，请保留数据目录，避免新建同名项目代替恢复。

### 怎样检查和找回演示数据

备份、恢复和重置在准备过程中可取消。已经完成的备份会保留，正式切换数据目录后请等待完成。1.2.0 修正了 Mac 恢复 PostgreSQL 备份后目录权限过宽的问题。若旧版本恢复后无法启动，请保留已有备份，停止应用，在新版中校验原备份后重新恢复。

1. 先停止应用，打开「数据与备份」，点「创建备份」。工作台会核对副本和原数据。备份包含托管的数据库、上传文件和实例信息，不包含外部存储。请在原电脑、原系统用户下使用。
2. 选择备份时间，点「校验」。校验期间可以取消，不会切换数据。通过后可看到数据库类型、文件数、大小、校验时间和恢复预计所需空间。结果仅代表上次校验，恢复前会重新核对。
3. 点「恢复」并核对时间。若当前已有数据，工作台会先保留一份备份。重置后即使还没启动过，也会检查所选版本的数据库类型和初始化脚本。版本不兼容时，请切换到匹配的构建后再试。校验不能代替业务数据检查。
4. 如果重置或恢复时意外中断，首页可能暂停启动。在「数据与备份」点「找回中断前的原数据」，核对时间再确认。工作台仅在当前目录缺失、原目录唯一、数据与备份摘要一致且没有数据库运行标记时放回原目录。找回后请重新启动应用，确认最近记录和图片都还在。

如果无法找回，请保留整个数据目录，尤其是 current、previous- 开头的目录和 backups。不要删除运行标记或反复重置。备份文件缺失、存在多个候选目录或数据不一致时，请先核查原文件。

恢复空间估算包含待恢复文件和当前数据的自动备份。安装器也会在解压安装包和各运行库前检查空间。实际占用受文件系统、并发写入等因素影响，系统无法提供剩余空间时仍会尝试操作。

### 再试多个服务

添加 [examples/service-group](examples/service-group)，选择整个目录。向导识别根目录的 [runcask.json](examples/service-group/runcask.json)，不需要手工逐个加服务。示例无需数据库。

```json
{
  "main": "portal",
  "services": [
    {"name":"stock","dir":"stock","route":"/inventory","health":"/health","dependsOn":["prices"]},
    {"name":"prices","dir":"prices","health":"/health"}
  ]
}
```

工作台先启动 prices，健康检查通过后启动 stock，最后启动 portal。首页显示 `portal -> stock -> prices 19.00`。访问 `/inventory/health` 可看到 stock。配置 route 后转发时会去掉此前缀。未配置 route 的 prices 只在服务间直接调用。应用通过 `P2A_STOCK_URL` 和 `P2A_PRICES_URL` 等环境变量读取动态地址。

- 支持一个通用主服务和最多八个无状态辅助 HTTP 服务，共用所选 Java 大版本，各自有独立进程和动态端口。仅主服务配置数据库、缓存和前端。辅助目录使用工程内的相对路径。
- 各服务须监听本机，接受指定端口。健康检查路径应能直接返回 2xx。服务依赖不能成环，服务名、目录不能重复，路由不能相互覆盖。
- 仅适合可独立启动的演示服务。依赖注册中心、跨机器部署、容器、消息队列或各自持久数据库的系统仍需自行适配。

## 构建与运行库

工具可识别 Java 8、17、21、25，按版本要求向上选择。Java 22 到 25 使用 25。默认无法推断时选 17。较新的语法、预览特性、专用工具链或固定插件版本可能需要调整工程。

Gradle 的 application 项目会处理入口和运行依赖。常见 Spring Boot 项目使用 bootJar 或 bootWar，Micronaut 使用 shadowJar，Quarkus 使用独立 uber-jar。也可以直接选择能用 `java -jar` 启动的自包含 JAR 或可执行 WAR。需外置 Tomcat 的 WAR、缺少依赖的瘦 JAR 和单独的 Quarkus fast-jar 入口不能直接使用。不能自动识别动态脚本时，请先用项目自己的构建方式生成独立产物。

Gradle 8.14.3、9.2.1、PostgreSQL、SQLite 和 H2 驱动可按需联网下载至用户目录并检查 SHA-256。Java 25 配合 Gradle 9。Java 8、21、25 的 Mac JDK 和对应的 Windows JRE 可按需下载。Java 17、Maven、Node、MySQL、Redis 等工具的自动安装需要 Homebrew。工作台会先显示待安装清单，不主动开启系统服务。若本地离线运行库文件损坏或摘要异常，工作台会标记为「异常」并提供「备份异常文件并重新下载」（先下载官方版本并核对 SHA-256，校验通过后再将旧文件改名备份为 `*.corrupt-*` 并写入新文件，不会直接覆盖原文件）；命令行也可使用 `bash tools/windows-deps.sh --backup-corrupt <组件名>`。

默认缓存位于 `~/Library/Application Support/Runcask` 下的 portable 和 runtimes。开发工具下载与项目的构建依赖联网开关分开。离线模式需要已有依赖，无法阻止工程本身联网。构建副本和临时库仍以当前用户权限运行。只运行可信项目、插件、JAR 和 SQL。手动变更工具或外部依赖后选择强制重建。

### 可选命令行操作

进入解压后的 Runcask 根目录。以下是 Java 25 和 SQLite 的独立示例，输出目录或文件名已存在时请改用新名字。新应用请另选固定的 p- 加 16 位小写十六进制标识，升级同一应用继续使用原标识。

```bash
bash tools/java-runtimes.sh jdk25
bash tools/java-runtimes.sh jre25.zip
bash tools/portable.sh gradle9
bash tools/portable.sh sqlite
mkdir -p local/exports
bin/runcask build -offline -java 25 -db sqlite -sql seeds/visits.sql -out local/counter25 examples/gradle-shop
bin/pack -bundle local/counter25 -id p-677261646c652501 -title 本地计数器 -dest local/exports/Counter.exe
(cd local/exports && shasum -a 256 -c Counter.exe.sha256)
```

Java 17 的三服务示例需要本机已有 JDK 17。

```bash
bash tools/portable.sh gradle
bash tools/windows-deps.sh jre.zip
bin/runcask doctor examples/service-group
mkdir -p local/exports
bin/runcask build -offline -out local/group examples/service-group
bin/pack -bundle local/group -id p-7365727669636501 -title 多服务示例 -dest local/exports/Services.exe
```

## 安装包体积

默认按需携带运行库，并压缩启动器、应用 JAR、SQL 和网页内容。已压缩的运行库和媒体文件通常直接写入，解压后原始文件不变。导出记录里的「压缩节省」指外层压缩本身减少的字节，版本间大小差异还取决于新增功能、运行库和业务内容。请为解压和升级备份留出空间。

## 核对安装包

在「构建与打包 → 最近导出」点「全部校验」，会逐一检查当前项目的全部导出记录。中途可取消。历史导出和构建记录不再因条数上限自动丢弃仍在磁盘上的产物，列表默认折叠展示，可按需展开查看。缺少 .sha256 且安装包仍与导出记录一致时，可点「补回校验文件」。工具会重新计算摘要并仅创建缺失文件，已存在的文件不会被覆盖。

## 双端打包与升级

**首次切换到新版 Mac Lite**　旧版工作台可能要求清单包含全部四个离线组件。1.6.0 完整版的内置更新器会拒绝 Lite 目标包，1.6.0 Lite 的内置更新器也可能在校验原目录时中止。即便已手动下载 JRE，旧程序仍会检查原始清单。

1. 退出旧工作台，保留原目录和用户数据。把新版 Lite 完整解压到另一个目录，打开其中的 `Runcask.app`。
2. 核对项目和数据。如需旧安装包或构建结果，将原目录的 `local/exports/` 复制到新目录，避免覆盖同名文件，再到「环境检查」重新检查。
3. 确认项目可用后再处理旧目录。以后使用带有本次修复的工作台更新器，可识别完整包和 Lite 包。Lite 升级到 Lite 会保留用户另行下载的组件。同版本的不同包请手动解压，自动更新只安装更高版本。

**Windows x64 打包工作台（v1.6.0 新增）**　在 Windows 10/11 上，解压 `Runcask-2.0.2-Windows-x64-Lite.zip` 双击 `Runcask-Studio.cmd`（或在源码根目录执行 `.\tools\build-windows.ps1` 后运行 `.\bin\studio.exe`）即可打开完整的图形打包工作台：
- **模式自动区分**：可执行文件同级目录含 `app\manifest.json` 时以「已安装应用接收端」模式运行（数据位于 `%LOCALAPPDATA%\Runcask\<项目ID>`）；否则自动进入「打包工作台」模式（数据独立位于 `%LOCALAPPDATA%\Runcask-Studio`，也可通过 `--builder` 显式指定）。
- **内置纯 Go 离线运行库下载与修复**：在 Windows 上点击「环境检查 → 自动配置缺失工具 / 备份异常文件并重新下载」，或在 PowerShell 运行 `.\bin\runcask.exe deps all` / `.\bin\runcask.exe deps -backup-corrupt jre.zip`，均由内置纯 Go 下载器完成 HTTPS 下载、SHA-256 校验与异常文件安全备份（无需 Bash / Homebrew），并自动解压便携 MySQL 8.4 / Garnet 缓存 / PostgreSQL 17 供 Windows 本机试导入与试运行。
- **桌面原生交互**：支持原生文件夹选择窗口、资源管理器定位导出文件、系统托盘控制，以及安全将旧版本产物移入 Windows 回收站。

**旧版 Project2App 与 Runcask 1.5.4 / 1.5.5 升级路径**　Runcask 1.6.0 兼容旧版 Project2App 的无数据库实例状态、旧版单文件安装包解包（含 `Project2App.exe` 与 `Runcask.exe` 启动器格式校验）以及旧版 Ed25519 更新清单（`Project2App feed v1` 与 `project2app-mac-arm64`）。不同版本的升级方式如下：
- **Windows 接收端**：改名前的 `Project2App` 客户端请直接运行新版 Runcask `.exe` 安装包完成一次性迁移。安装器会自动检测 `%LOCALAPPDATA%\Project2App\<项目ID>`，先校验兼容性并创建冷备份，再经校验迁移数据、备份和更新订阅到 `%LOCALAPPDATA%\Runcask\<项目ID>`（若新旧目录同时存在数据，或迁移中断后新目录数据缺失/与迁移记录不一致，将中止自动恢复并提示可用归档和备份路径，绝不覆盖业务数据）。迁移后或 `Runcask 1.5.4+` Windows 客户端均可继续使用在线自动更新。
- **Mac 原 Project2App 用户**　改名前客户端使用不同的签名前缀。请手动解压新版。工作台沿用 `~/Library/Application Support/Runcask/` 或旧 `Project2App/` 下的项目、运行库、密钥和更新偏好。取消的订阅不会自动重开，历史目录的自动安装设置冲突时默认关闭。
- **Mac 1.5.4 用户**　旧更新器要求固定的 17 项清单。可手动安装，或由发布方在准备好离线组件后用 `python3 -B tools/mac-release.py --local --compat-154 dist/Runcask-Mac-compat154.zip` 生成本地过渡测试包。该包把 `windows-deps.sh` 放进 `Runcask.app/Contents/Resources/`。正式分发见发布前检查。不同内容的同版本包要使用独立的更新清单。
- **Mac 1.5.5 及以后的旧完整版用户**　请使用含四个离线组件的更高版本标准完整包更新，或按上面步骤手动换用 Lite。发布方应在原版客户端实测对应更新包。修复后的更新器不能替换旧程序里已经编译好的首次升级逻辑。
- **发布端过渡签名**：如仍需向改名前的旧 `Project2App` 客户端推送旧格式（含 `Project2App.exe`）过渡更新，可使用 `bin/pack update-feed -legacy-signature` 显式按旧前缀签名。

**SQL 风险预览覆盖范围**　SQL 预览与扫描会在方言词法分析后检查常见的删表/截断（`DROP TABLE` / `DROP DATABASE` / `DROP SCHEMA` / `TRUNCATE`）以及无条件或常见恒真条件 `DELETE`（含 `WITH` 数据修改 CTE、`EXPLAIN ANALYZE`、以及 `WHERE TRUE OR ...`、`WHERE 1=1 OR ...`、`NOT (1=2)` 等布尔/算术恒真表达式）。静态扫描无法穷尽复杂业务表达式、触发器、存储过程或数据库函数副作用，请在导入前人工复核脚本并以临时试导入结果为准。

**在 Windows 打开或退出**　安装后双击桌面快捷方式，工作台会在浏览器打开。关闭网页后，应用可能仍在运行。点通知区域里的 Runcask 图标可再次打开工作台，右键可选「停止应用并退出工作台」。安装新版本或卸载前请先退出。托盘不可用时，可再次双击快捷方式进入工作台。应用内的「停止」只停止当前项目。首次安装可选择是否安装。已有版本才提供升级、卸载和取消，卸载还需要再次确认。

**核对界面文案**　前端国际化文案被误判时，在项目设置里填写「已核对的界面文案」，每行输入一条完整的可公开短语，保存后再构建。命令行可用 `-ui-labels` 指定。只适用于前端对象的 password、passwd、pwd 和 token 文本标签，最多 32 条。匹配后仍会显示提示。清单保存匹配摘要，项目设置本身会保存输入文字，切勿填写真实口令或密钥。模板不继承这些例外。环境变量使用 local 等示例回退值或特定数据库弱口令默认值时会提醒，请在对外演示前移除。

**首次打开**　请从工作台或本机启动器进入，启动链接仅可使用一次。不要把启动地址发给别人。全新 Mac 分发版按需创建项目，清单位于 `~/Library/Application Support/Runcask/studio/`。已有 `C2C/studio` 的电脑沿用原位置，不移动旧数据。用 `P2A_DATA` 可指定其他数据根目录。

**迁移演示库**　适用于通用项目的 MySQL、PostgreSQL、H2 和 SQLite。保留原脚本内容和顺序，在 SQL 列表末尾另起一行填写 `migrations/V2__add_note.sql`。后续使用 `V3__说明.sql` 等递增编号，文件名需以大写 V 和正整数开头，编号后写两个下划线。工具按列表顺序运行，不会自动扫描目录。编号迁移文件内请直接写 SQL，不要嵌套 SOURCE 指令。原版 C2C 专用固定脚本、数据库改名、改动已执行脚本或更换引擎均不支持自动迁移。

1. 用脱敏测试数据试导入，检查脚本可信、只修改本项目数据库。备份外部文件或远程系统须单独安排。
2. 先停服并备份，构建新版本，更新程序后首次启动时会核对历史脚本摘要，在冷备份后对独立副本执行新增脚本。脚本出错时不切换原目录。成功后记录累计摘要，重启不重跑。业务程序自身启动失败、外部副作用或业务数据逻辑错误不会触发自动回滚。
3. 需要回退时，先保存最新数据，再用匹配版本和迁移前备份恢复。用新版恢复旧备份后再次启动仍会执行新增迁移。恢复备份会替换托管数据，请先保留其他自定义目录。

**凭据和备份**　冷备份覆盖实例目录中的 `data`、`uploads`、`upload-dir`、`files`、`storage` 和 `state.bin`。Mac 新写的实例凭据由本机独立密钥保护。默认密钥文件为 `~/Library/Application Support/Runcask/keys/state-v1.key`，请在受保护的位置与数据备份分开保存，丢失后无法恢复加密凭据。该文件不属于更新签名密钥。旧明文实例可读，已有备份不会自动重新加密。Windows 沿用当前账户的 DPAPI。实例凭据以外的业务文件并未整体加密。

**构建设置**　在项目配置中可调 Java 堆上限（默认 384 MB，可选 128 至 16384 MB）、健康检查路径（要求返回 2xx）、附加代理路径（逗号分隔，保留前缀）以及相对前端目录的产物路径。命令行分别使用 `-heap`、`-health`、`-routes`、`-web-dir`。MySQL 应用默认使用增删改查权限。使用受信任的自动建表框架时可开启表结构权限（`-ddl on`），这也允许删表、触发器、存储过程、临时表和锁表。开启后若无额外 SQL 文件，应用自己的 Spring 初始化配置会生效。启动脚本可能多次执行，请先检查幂等性。PostgreSQL 项目使用本库所有者角色。

**前端**　保留 npm、pnpm 或 Yarn 中一种锁文件。安装对应工具后再构建。支持常见 Vite 字面量 outDir 和单个 Angular `dist/项目名/browser`，无法自动识别时请明确填写产物目录。

**整理旧版本**　在「最近导出」出现「整理旧版本」后可查看待处理文件（包括超过最近三次的已登记旧导出、旧构建、配套 HTML 报告，以及同项目归属的未登记旧产物）。服务端会为本次核对生成包含文件、校验文件、HTML 报告及磁盘更新清单状态的快照编号，前端仅提交确认编号（支持大量历史记录清理）；刷新、轮询与执行前都会重新核对磁盘更新清单和构建目录内容，若输出目录或更新清单出现新增、缺失、替换或校验异常，工作台会自动中止或暂停相关清理并要求重新核对。保留最近三次构建与导出、当前构建和已识别的更新清单引用包。未登记安装包若配套 `.sha256` 校验不匹配或格式异常，会自动跳过并提示异常，不会移动该文件；若缺少 `.sha256` 校验文件，会单独向用户二次确认。手动移除的旧文件仅清理记录。已登记导出缺少配套校验文件时仍会核对清单记录的内容摘要，内容异常则停止。工作台在输出目录所在的卷暂存并二次复核后，通过 Mac 系统接口移到废纸篓。若磁盘或权限不支持或复核异常，工作台会尝试移回，并保留清单。清空废纸篓后才会释放空间。运行数据、备份、其他项目文件和源码存档不会被自动清理。

**本机诊断日志**　构建或启动失败时，可在诊断面板或「运行日志」点「打开原始日志」，查看仅当前用户可读（`0600`）的 `studio/last-diagnostic.log`。日志自动对连接串口令、JVM `-D` / Gradle `-P` / CLI 参数中的口令与令牌、环境变量、Bearer/Basic 凭据及 PEM 私钥脱敏，同时保留开头 128 KiB 与末尾 384 KiB（防止长构建日志截断末尾真实报错）。构建/启动成功、任务取消或切换项目后会自动清理。

## 订阅更新

「版本更新」默认关闭。Windows 接收端只更新当前安装的项目。Mac 仅完整解压的分发目录可自动更新，源码开发目录保留手动构建。该功能不自带公共更新服务器。由发布者提供清单地址和独立核对过的公钥。首批旧版客户端需要手动安装支持此功能的版本。

1. 在「版本更新」填写 HTTPS 清单地址或本机 JSON 文件的绝对路径，再输入发布者的 Base64 公钥。地址不能带口令、查询串或片段。请单独向发布者核对公钥。
2. 点「保存并检查」并确认。程序会校验 Ed25519 签名、项目标识、版本、大小和 SHA-256。只接受更高的稳定数字版本，例如 1.2.0。更新包最大 4 GiB。
3. 勾选自动更新后，每次启动会检查并下载，停止应用并正常退出工作台时安装。未勾选时可手动检查并点「退出并安装更新」。点「取消订阅」可撤销待安装任务。安装期间请不要再次启动。下次启动后核对版本。
4. Windows 更新会核对原程序并先备份已有数据。数据库脚本不兼容时停止更新。Mac 更新只替换分发包管理的程序、运行库和说明文件，保留示例、导出目录和项目数据。旧文件在工作台目录下的隐藏文件夹 `.previous-版本号-…` 中。安装中断时请先保留该文件夹。后续成功更新会尝试清理上次更新留下且可完整校验的旧程序副本。

下载时可查看进度，也可点「取消本次检查或下载」保留订阅。每次重新检查都会取消原来的待安装任务，重新验证签名清单。缓存包完整且符合清单时，无需再次下载。若缓存损坏，程序会重新下载并在校验成功后替换。检查失败或没有更高版本时，退出不会自动安装旧任务。上次的安装结果会单独显示。

1.2.0 客户端在安装前会再读取一次签名清单，最多等待 15 秒。请保持本机文件或 HTTPS 服务可用。如果清单失效、变更或无法读取，将暂缓安装。Mac 替换完成后再次核对版本、受管文件和签名，校验失败时尝试放回原程序。

### 从界面发布项目更新

1. 在同一项目提高版本号并导出。到「构建与打包 → 最近导出」，核对文件名并点「生成更新清单」。确认后会重新校验安装包，首次生成此项目的发布密钥。工作台只写入本机，不会上传。
2. 在「打开私钥备份目录」中单独安全备份对应项目的 .key 文件，保留原名。默认位置为本机数据根目录下的 studio/publisher-keys。不要把私钥与安装包放在一起。若使用已有命令行渠道，请沿用原发布密钥和清单。
3. 按提示把指定 EXE 和 update-项目编号.json 放入同一发布目录。先提供 EXE 再替换清单。不要共享整个工作台输出目录。通过独立渠道核对「复制公钥」的内容。接收者填写自己可访问的清单路径或 HTTPS 地址。
4. 后续发布沿用该项目和密钥。不同内容必须提高版本号。更换项目、原清单损坏或密钥不符时不会覆盖。未签名 Windows 试用包仍可能出现系统提示。更新清单签名与 Windows 代码签名分别核验。

### 在命令行发布更新

在 Mac 工作台根目录执行。发布密钥只创建一次，保存在项目外并单独安全备份。不要把私钥放进发布目录或发送给接收者。更新签名独立于操作系统的代码签名。

```bash
mkdir -p "$HOME/.runcask-keys"
chmod 700 "$HOME/.runcask-keys"
bin/pack update-key -key "$HOME/.runcask-keys/myapp.key"
```

记录屏幕上输出的公钥。将同一项目的新安装包放到独立发布目录，项目标识保持一致并提高版本。以下示例假定 PG.exe 已生成。

```bash
bin/pack update-feed -key "$HOME/.runcask-keys/myapp.key" -file local/exports/PG.exe -out local/exports/pg.json
```

只把相应的 JSON 和安装包复制到同一发布目录，先提供安装包再更新清单。Mac 分发 ZIP 也可用同一命令签署，请使用独立的清单名。不同项目应使用不同密钥与清单。发布者需自行提供本地文件或 HTTPS 服务，本工具不会自动上传。

## 发布前检查

本批 Windows 包是未签名的内部试用版。已在 Mac 交叉编译和试解压，未做 Windows 实机验证。Mac 试用版使用本地签名，没有 Apple 开发者签名或公证，换机可能受系统安全策略限制。SHA-256 用于校验文件内容，不能证明发布者身份。正式分发前请审查数据、组件许可和运行环境。

- Windows 正式签名需要可用的 osslsigncode。使用环境变量 P2A_SIGN_PFX 与 P2A_SIGN_PASSFILE 分别指向项目外部的 PFX 和口令文件，均使用绝对路径且只允许当前用户读写。可通过 P2A_SIGN_CA 提供 PEM 证书链，通过 P2A_SIGN_TSA 提供 HTTPS 时间戳服务。只在可信发布环境中设置。启用工作台的签名选项或给 bin/pack 添加 `-sign`。内置启动器和安装包均签名并验签。失败时停止发布。临时测试证书只用于流程验证。
- Mac 开发者可在完整源码目录运行 `python3 -B tools/mac-release.py --local local/exports/Trial.zip` 生成本地试用包。正式构建将 `--local` 换为 `--identity "Developer ID Application: 证书名称"`。需要提交 Apple 公证时显式增加 `--notarize 钥匙串配置名`。本次没有提交公证。
