# Third-Party Notices & Runtime Licenses

The Project2App source repository contains only Go standard-library code, Swift macOS shell code, build/verification scripts, documentation, and small example projects. **No third-party runtime binaries are committed to this repository.**

When you download portable build tools or bundle Windows runtimes via `tools/portable.sh`, `tools/java-runtimes.sh`, or the workbench UI, the following third-party components are fetched directly from their official upstream releases (with pinned SHA-256 verification in [tools/runtimes.json](tools/runtimes.json)):

| Component | Purpose | Upstream Project | License |
|---|---|---|---|
| Eclipse Temurin JDK / JRE (8, 17, 21, 25) | Local build JDK (macOS) & bundled Windows x64 JRE | [Adoptium / Eclipse Temurin](https://adoptium.net/) | GPLv2 with Classpath Exception |
| MySQL Community Server 8.4 | Optional standalone MySQL runtime | [Oracle MySQL](https://dev.mysql.com/) | **GPLv2** |
| PostgreSQL 17 (via Zonky embedded binaries) | Optional standalone PostgreSQL 17 runtime | [PostgreSQL](https://www.postgresql.org/) / [Zonky](https://github.com/zonkyio/embedded-postgres-binaries) | PostgreSQL License / Apache-2.0 |
| Microsoft Garnet | Optional Redis-compatible Windows cache server | [microsoft/garnet](https://github.com/microsoft/garnet) | MIT |
| .NET Runtime | Runtime required by Garnet on Windows | [dotnet/runtime](https://github.com/dotnet/runtime) | MIT |
| Gradle (8.14.3 / 9.2.1) | Optional portable Gradle build tool | [Gradle](https://gradle.org/) | Apache-2.0 |
| PostgreSQL JDBC Driver | JDBC driver for PostgreSQL projects | [pgjdbc](https://jdbc.postgresql.org/) | BSD-2-Clause |
| H2 Database Engine | Embedded Java SQL database driver | [H2 Database](https://www.h2database.com/) | MPL-2.0 / EPL-1.0 |
| sqlite-jdbc (Xerial) | Embedded SQLite JDBC driver | [xerial/sqlite-jdbc](https://github.com/xerial/sqlite-jdbc) | Apache-2.0 |

## Redistribution Note

If you publicly redistribute self-contained Project2App archives or generated Windows installers that bundle **MySQL Community Server (GPLv2)** or **OpenJDK/Temurin (GPLv2 + Classpath Exception)**, ensure you comply with the respective upstream licenses (including providing the GPLv2 license text and corresponding source offer where required).
