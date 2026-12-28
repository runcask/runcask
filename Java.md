# Project2App · Java 8 / 17 / 21 / 25

[配置模板、PostgreSQL、Gradle、SQLite、H2、多服务项目及更新发布](PORTABLE.md)

**第一次使用**　建议先添加 [http8](examples/http8) 体验打包和启动。要体验数据库导入，请添加 [mini-java](examples/mini-java)，使用下方两份 SQL。每个应用使用单独的项目标识。

## 用五步向导生成 EXE

打开 [Project2App.app](Project2App.app)，选择左侧「打包向导」。各步保存后再进入下一步。退出向导会保留已经保存的设置。

1. **选择项目**　继续当前项目，或点「添加新项目」填写名称、版本和源码目录。新项目会分配单独的数据目录。
2. **检查环境**　确认模块、前端和 Java 版本，修改后点「保存识别设置并重新检查」。有多个候选入口时可选择正确的目录。缺少工具时点「自动配置缺失工具」，核对清单后再确认。
3. **数据库**　无数据库的项目可直接继续。MySQL 项目建议先核对脚本顺序，再用临时库试导入。已有数据库不会被导入设置覆盖。
4. **品牌外观**　填写发布方、主题色、欢迎语和启动文案，按需选择正方形 PNG。安装窗口、工作台启动提示及桌面快捷方式会使用相应设置。Windows 安装窗口依赖系统 PowerShell 与 Windows Forms，加载失败会使用系统确认框。图标用于安装窗口、工作台和快捷方式，资源管理器里的 EXE 文件图标保持不变。
5. **生成 EXE**　核对信息，可先点「预检源码」。点「一键构建并导出」并确认构建。完成后在「最近导出」校验或定位安装包。

### 工具如何配置

工作台启动和重新检查时查找常见的 JDK、Homebrew、SDKMAN、NVM、Maven、Gradle、MySQL 和 Redis 路径。只更新当前工作台进程的环境。通过 Homebrew 安装工具会修改本机已安装的软件，工作台会先让你确认，不主动启动系统服务。Mac 需要事先有 Homebrew 才能自动安装 Node（含 npm）、Maven、OpenJDK 17、MySQL 8.4、Redis 等组件。没有 Homebrew 时可以手动安装所缺工具后重新检查。

Gradle 和 JDBC 驱动下载到用户目录。Apple Silicon Mac 缺少 Java 8、21 或 25 的 JDK 时，工作台调用随附脚本按需下载并核对摘要，Windows Java 8、21 和 25 的 JRE 同理。已有文件不一致时会停止。Windows 离线包中的 Java 17、MySQL、Garnet、.NET 及启动器仍需随工具一起保留，缺失时按「环境检查」显示的路径补齐。构建依赖的联网开关与工具安装分开控制。

### 增量构建和敏感信息检查

- 以本项目上次成功构建为基础。工作台先核对清单和文件摘要，再根据暂存文件内容、项目选项和工具信息分别判断前端、后端能否复用。失效时自动重新构建。每次仍会收集 SQL、核对产物，并重新生成完整的安装包。若外部依赖、环境变量、工具链或构建插件有变动，请勾选「本次强制全部重新编译」。
- 「预检源码」用于定位风险，可能包含开发配置。「检查当前构建」检查实际可交付的副本。工作台生成新版本、导出以及试解压时检查资源，报告文件位置、类别和行号，不展示命中值。高风险项会中止相应步骤。请将固定凭据改为运行时提供，并核对数据库和外部服务地址。
- 检查覆盖常见配置、JAR 内顶层文本资源、网页脚本、SQL 和私钥文件等。单个可检查资源上限 64 MiB，总计 384 MiB。源码预检跳过常见构建目录及依赖目录。工具不反编译字节码，不递归分析嵌套依赖，也无法识别所有混淆内容或业务表内的个人信息。通过检查后仍需人工复核。
- 本次 C2C 内置演示使用单独的 `Windows-C2C/demo-guided`。构建只在临时副本中清理已识别的 C2C 登录表单预填值。既有源码、原演示和旧 EXE 保留，请勿对外发送旧包。若当前项目仍选中旧构建，点「切回内置版本」或从源码重新构建。登录时请使用自己的演示账号。

## 在 Mac 上添加项目

1. 如果旧版工作台正在运行，先停止应用、退出工作台，再从本目录打开 [Project2App.app](Project2App.app)。保留相邻的 bin 和 Windows-C2C 目录。
2. 点「项目管理 → 添加项目」，选择包含 pom.xml、build.gradle、build.gradle.kts 或单个可执行 JAR 或 WAR 的文件夹。初次体验可选 [examples/mini-java](examples/mini-java)。填写名称和版本，其他设置可先留空。首次下载依赖时勾选「允许下载缺失的构建依赖」。
3. 点「添加并切换」，查看「构建与打包」中的启动模块、首页、接口前缀、脚本顺序及将要携带的组件。有多个入口时，在「源码检查」点选候选目录、模块或 JAR。确认自动填入的路径，再保存设置。
4. 点「仅构建」，成功后从「应用概览」启动。也可选择「一键构建并导出」，输出到 [local/exports](local/exports)。导出不会复制你在工作台运行期间新增的记录。
5. 项目标识决定数据位置。换应用时使用「添加项目」。修改启动或导入设置后要重新构建，单独切换完整运行库可以直接重新导出。旧导出文件保留。

## 如何纠正识别结果

|设置|填写方法|
|---|---|
|后端目录|默认查根目录和一级子目录。更深的路径可填 services/order。|
|启动模块|相对后端目录，如 admin。Maven 用 -pl 和 -am，Gradle 按框架选择 bootJar、bootWar、quarkusBuild、shadowJar 或 build。|
|已有可执行 JAR|填相对路径，如 target/demo.jar，清空后端目录和模块。接受带 Main-Class 的独立 HTTP JAR 或可执行 WAR。|
|前端目录|有 package-lock.json 时优先使用 build:prod，其次 build。通常输出 dist，react-scripts 输出 build。可直接填带 index.html 的静态目录。填 none 交给后端。|
|打开页面|本地路径如 /、/login 或 /api/hello。无独立前端时所有请求转给 Java。|
|接口前缀|独立前端默认 /api，支持从 .env.production 读取常见变量。/prod-api 默认去掉前缀，其余保留。可手动指定。|
|缓存|自动识别常见 Spring Redis 配置，也可手动开启。关闭前先移除已配置的外部 Redis 连接。|

## Java 运行库和框架

在「项目识别与启动设置」中可选择 Java 8、17、21、25，也可保留自动选择。扫描器读取 Maven 或 Gradle 的常见版本声明。成品 JAR 会检查启动类和基础类文件，跳过多版本 JAR 内的可选版本目录。无法推断时默认 Java 17。项目需要 Java 9 至 17 时选择 17，需要 18 至 21 时选择 21，需要 22 至 25 时选择 25。手动选择过低会收到提示。动态构建脚本和嵌套依赖仍可能需要人工确认。

|项目|运行方式|
|---|---|
|[普通 HTTP，Java 8](examples/http8)|支持 server.port、server.address 系统属性和 PORT、HOST 环境变量。按需提供 DB_URL、DB_USERNAME、DB_PASSWORD、REDIS_URL。|
|[Spring Boot，Java 17](examples/mini-java)|使用 Spring 数据源、常见 Druid 主库和 Spring Boot 2/3 Redis 配置。内置 C2C 保留原初始化和登录流程。|
|[Micronaut，Java 17](examples/micronaut17)|使用独立可执行 JAR。按需设置 MICRONAUT_SERVER_HOST、MICRONAUT_SERVER_PORT、DATASOURCES_DEFAULT_* 和 REDIS_URI。Gradle 工程需要 shadowJar 任务。|
|[Quarkus，Java 21](examples/quarkus21)|源码构建请求 uber-jar，按需设置 QUARKUS_HTTP_*、QUARKUS_DATASOURCE_* 和 QUARKUS_REDIS_HOSTS。不能单独使用依赖相邻目录的 quarkus-run.jar。|

支持一个主 HTTP 后端、可选前端和最多八个无状态辅助服务。应用要接受动态端口并仅监听本机。外置容器 WAR、其他外部数据库、Java 预览特性和高于 Java 25 的项目不在本次支持范围。Gradle Wrapper 需要允许下载，离线模式使用本机 Gradle。

这台 Mac 已准备 Java 8、17、21 和 25。Java 25 可单独按需下载，见新手指南。其他 Apple Silicon Mac 可运行 `bash tools/java-runtimes.sh` 下载并校验对应的 Zulu JDK 与 Windows x64 JRE。默认位置是 `~/Library/Application Support/Project2App/runtimes`，可用 P2A_RUNTIMES 覆盖。也可通过 P2A_JAVA8、P2A_JAVA17、P2A_JAVA21、P2A_JAVA25 指定 JDK 主目录。Java 17 沿用已有安装与 Windows-C2C/deps/jre.zip。该脚本不改变系统默认 Java。

## 用两份 SQL 初始化数据库

在「项目管理 → 数据库与 SQL 导入」中选择独立 MySQL，填写 demo_db。点击「追加 SQL…」或粘贴文件路径，每行一个，按执行顺序排列。使用示例项目时可填以下两行。

```text
seeds/01.sql
seeds/02.sql
```

1. 在可视化列表中点「上移」「下移」或「移除」调整入口文件。点「恢复自动查找」会清空手动列表。
2. 点「预览顺序」查看 SOURCE 展开顺序、大小、建表和写入语句数量、可能的删表或清空操作。统计基于常见格式，无法识别所有 SQL 语法。
3. 确认来源可信后点「临时试导入」。工作台会启动独立 MySQL，执行脚本并列出表或视图，再关闭和清理临时库。若脚本错误，页面会尽量指出段号、文件名和合并脚本行号。改变顺序后应重新试导入。
4. 保存项目设置，再执行构建。试导入不保存业务数据，正式启动使用构建时收集的脚本。

第一份创建 demo_item，第二份插入一条记录。示例首页只展示 Java 服务状态。查看数据库导入结果需通过使用该库的业务接口。留空会依次查找后端 sql、根目录 sql、模块资源目录和根目录，优先 init.sql，其次 schema.sql 和 data.sql。没有脚本时可创建空库。此例使用 MySQL 8.4 的 UTF-8 SQL 文件，单个最多 128 MiB，合计最多 256 MiB。支持独立一行的 SOURCE 相对路径，引用不能越界、重复或循环。同一文件可能因 SOURCE 拆成多段，页面按实际执行顺序展示。

只在首次初始化时导入，脚本用独立库的临时账号执行。应用账号可查、增、改、删，依赖自动建表或迁移的项目需预先准备表结构。库名或脚本变化时会阻止自动覆盖，建议增加独立项目试用。重置会先备份已有数据，下一次启动按当前版本重新初始化。备份范围为托管 data、uploads 和实例信息，恢复限相同用户和兼容版本。

## 取消任务和保留旧版本

- **只想打包上次成功的版本**　点「构建与打包 → 导出当前版本」。重新扫描只更新识别结果。同一项目、同一构建设置下，新构建失败或中途取消后仍可使用上次成功的版本。修改了源码或 SQL 内容时，要点「仅构建」或「一键构建并导出」才能带入新内容。保存新的源码路径或识别设置后，需要重新构建或从历史中切换。
- **希望中途停止**　在顶部进度区点取消并确认。启动、构建、导出、校验安装包和 SQL 试导入均可取消。已进入运行状态的应用请用「停止服务」。清理进程和临时文件可能需要一点时间。一次性构建和导出时，若构建已经成功，取消后续导出仍会保留新构建。已经完成的安装包会保留。使用命令行 `bin/pack` 时可按 Ctrl+C 取消。
- **担心磁盘不足**　Mac 上会显示输出磁盘的可用空间。已有构建时显示导出当前版本的估算值。重新构建并导出时，先按新源码所需运行库检查，构建后再计入应用大小。估算包含安装包、试解压副本和展开的运行库。编译缓存、其他进程写入和文件系统开销可能占用额外空间。空间不足时请腾出空间并重新检查。无法读取磁盘容量时跳过容量预判。
- **发给别人前确认文件**　从「构建与打包 → 最近导出」点「校验」。工作台会重新计算安装包的 SHA-256，与导出记录和同名 `.sha256` 文件比对。显示的是本次会话中上次检查的时间，移动或修改文件后请再查一次。「定位文件」会在访达中选中文件。出现不一致时，保留原文件并重新导出。校验值不能证明发布者身份。

## 出错时怎么处理

- **构建失败**　诊断卡片会尽量给出失败阶段、错误类别和修复建议。可复制诊断，不保存原始编译日志。首次构建缺少缓存时勾选「允许下载缺失的构建依赖」。仅含公开依赖的工程遇到镜像问题时，可另勾选「仅使用 Maven Central」。此选项使用临时 Maven 配置，会绕过用户私服设置。
- **启动失败**　查看版本、缺少类、组件注册、端口、数据库和缓存等提示。诊断依据常见错误文本，程序没有输出时可能只有退出或超时提示。
- **回到成功版本**　先停止应用，再打开「构建与打包 → 构建历史」，选择「切换到此版本」。工作台检查文件摘要、应用配置和初始化 SQL，已有托管数据会先备份。切换会恢复当时的版本号、运行库、框架、SQL 和入口设置，不会改写源码，亦不会将业务记录恢复到历史时间点。SQL 摘要相同仍不能保证应用自身的迁移完全兼容。历史文件缺失、校验失败或 SQL 不兼容时保留当前版本。

## Windows x64 安装包

构建前展示启动器及运行库大小，构建后展示含应用的安装包估算值。自定义图标和压缩包元数据会带来少量偏差。每个安装包只带所选版本的 Java。

默认只带所需组件。无 MySQL 时省略 MySQL 运行库，H2 或 SQLite 按需附带 JDBC 驱动，无缓存时省略 Garnet 与 .NET。精简 MySQL 保留服务、客户端、DLL、插件、消息和许可文件，移除调试符号、开发头文件、导入库及其他命令行工具。勾选「携带完整运行库」会带齐四个原始压缩包，实际启动的服务仍按项目决定。

下表使用重新构建的 C2C、三份已有 Java 示例和新版启动器。命令行生成的包可直接在输出目录查看，工作台的「最近导出」只记录通过工作台生成的包。Mac 上可在项目根目录执行以下命令核对本批文件。

```sh
(cd local/exports && shasum -a 256 -c *-Guided-Setup.exe.sha256)
```

|安装包|大小，按十进制 MB|
|---|---:|
|[C2C · Spring Boot / Java 17](local/exports/C2C-Guided-Setup.exe)|304.1|
|[HTTP / Java 8](local/exports/HTTP8-Guided-Setup.exe)|54.0|
|[Micronaut / Java 17](local/exports/Micronaut17-Guided-Setup.exe)|71.0|
|[Quarkus / Java 21](local/exports/Quarkus21-Guided-Setup.exe)|79.1|

以上为 Windows x64 内部试用包，同目录有对应的 .sha256 校验文件。本机用 Maven 构建了三个新增示例，已实际启动三个示例及 Spring Boot 示例并收到 HTTP 响应。已检查独立 MySQL 试导入、错误顺序提示、版本回退以及浏览器工作台导出。各框架自定义数据源和缓存组合未逐项验证。后续版本已实际用 Gradle 8 和 9 构建，见[新手指南](PORTABLE.md)。四个安装包均已试解压并校验，尚未在 Windows 实机启动。旧版 C2C 自检命令仍面向原演示工程。

本轮在 Mac 上走通了五步向导、增量复用和强制重建，验证了错误的运行库摘要会被拒绝。安装测试使用隔离目录和本地运行库，未实际联网安装 Homebrew 软件。C2C 在独立测试库中完成商品发布、编辑、下架、删除、订单、收货、评价及重启检查。安装和卸载核心逻辑也使用临时目录测试。尚未在 Windows 实机验证安装界面和快捷方式。

## 命令行

在 Project2App 目录执行。构建输出及安装包均需使用未占用的名字。新项目使用独立的 p- 加 16 位小写十六进制标识，后续同项目升级保留标识。

```sh
bin/project2app scan examples/mini-java
bin/project2app build -out local/my-demo examples/mini-java
bin/project2app build -reuse local/my-demo -out local/my-demo-next examples/mini-java
bin/project2app build -out local/my-db -db mysql -database demo_db -sql $'seeds/01.sql\nseeds/02.sql' examples/mini-java
bin/pack -bundle local/my-demo-next -title MyDemo -id p-636f646578000001 \
  -publisher '示例团队' -welcome '欢迎使用演示应用' -splash '正在启动演示应用' \
  -accent '#165348' -dest local/exports/MyDemo.exe
```

scan 和 build 均可指定 -java 8、17、21 或 25，以及 -framework spring、micronaut、quarkus 或 http。其他选项包括 -backend、-module、-jar、-frontend、-entry、-api、-prefix、-db、-database、-sql、-cache。build 支持 -offline 和 -central。-reuse 指向上一份可信构建目录，省略即全量构建。pack 可通过 -icon 指定正方形 PNG。pack 加 -full 可携带完整运行库。

**只使用可信项目和脱敏数据。** 扫描不执行构建脚本。构建副本仍有当前用户的执行权限。离线参数控制构建工具的依赖获取，无法限制项目代码联网。应用写死的远程服务、第三方连接和自定义数据源请在构建前移除。JAR 检查只覆盖部分常见配置。发布前请自行审查 JAR、前端资源及 SQL，确认没有实际凭据、私钥和个人数据。
