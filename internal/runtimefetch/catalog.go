// Package runtimefetch downloads and SHA-256-verifies pinned offline runtimes
// and portable build tools across macOS and Windows using only the Go standard library.
package runtimefetch

type artifactSpec struct {
	Name   string
	URL    string
	SHA256 string
	Prefix string
}

// Keep exact order aligned with tools/runtimes.json checks["internal/runtimefetch/catalog.go"].
var (
	winDepSpecs = []artifactSpec{
		{"jre.zip", "https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jre_x64_windows_hotspot_17.0.21.1_2.zip", "739d8f2fd286dc2736d55cc8c9260980baefd275ad48cda242335bb0f08e0795", "jdk-17.0.21.1+2-jre/"},
		{"mysql.zip", "https://cdn.mysql.com/Downloads/MySQL-8.4/mysql-8.4.10-winx64.zip", "3b950db31c33fb59252568c012bd9ee5fac50811e778ca7c8f1a0dc91686cd6f", "mysql-8.4.10-winx64/"},
		{"dotnet.zip", "https://builds.dotnet.microsoft.com/dotnet/Runtime/10.0.16/dotnet-runtime-10.0.16-win-x64.zip", "d1259eddbd6dcbceee3ec848373bbd22dffc49961807fea1912e2da29ce61e74", ""},
		{"win-x64-based-readytorun.zip", "https://github.com/microsoft/garnet/releases/download/v2.2.15/win-x64-based-readytorun.zip", "4edb21afc42d036b2e7feca27e982377988097428e32d0cdf300c07ca822d42a", "net10.0/"},
	}
	extraWinJRESpecs = []artifactSpec{
		{"jre8.zip", "https://cdn.azul.com/zulu/bin/zulu8.98.0.201-ca-jre8.0.514-win_x64.zip", "680069ab8e2f2a69f505314942d4e018f5a32161b96ba0281f473248512cf32d", "zulu8.98.0.201-ca-jre8.0.514-win_x64/"},
		{"jre21.zip", "https://cdn.azul.com/zulu/bin/zulu21.54.201-ca-jre21.0.13.1-win_x64.zip", "888995f738298e22c34c3e4bf72230573360e4b63a19455ec76c0bf59235a972", "zulu21.54.201-ca-jre21.0.13.1-win_x64/"},
		{"jre25.zip", "https://cdn.azul.com/zulu/bin/zulu25.38.201-ca-jre25.0.5.1-win_x64.zip", "6c2c84c1541ea2db58bf15387454b21911505ede8d02cfcb7afba2de680ae379", "zulu25.38.201-ca-jre25.0.5.1-win_x64/"},
	}
	pgJDBCSpec     = artifactSpec{"postgresql-42.7.15.jar", "https://repo.maven.apache.org/maven2/org/postgresql/postgresql/42.7.15/postgresql-42.7.15.jar", "9776fca62dfc84f312d5c1aff9791f6f3cf56d518a8eca4a3a8dca7a95ef8881", ""}
	pgMacARMSpec   = artifactSpec{"embedded-postgres-binaries-darwin-arm64v8-17.12.0.jar", "https://repo.maven.apache.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-darwin-arm64v8/17.12.0/embedded-postgres-binaries-darwin-arm64v8-17.12.0.jar", "31fcf0b329fa909e050c1bc615bdb0fd6180add1043c2612f5acd5a086449c0b", ""}
	pgMacIntelSpec = artifactSpec{"embedded-postgres-binaries-darwin-amd64-17.12.0.jar", "https://repo.maven.apache.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-darwin-amd64/17.12.0/embedded-postgres-binaries-darwin-amd64-17.12.0.jar", "aa639f96ffc1358a6191364835d93a8739289cee01d95ff1eab54ffe365625a8", ""}
	pgWinJarSpec   = artifactSpec{"embedded-postgres-binaries-windows-amd64-17.12.0.jar", "https://repo.maven.apache.org/maven2/io/zonky/test/postgres/embedded-postgres-binaries-windows-amd64/17.12.0/embedded-postgres-binaries-windows-amd64-17.12.0.jar", "bebadbe868ed53adb1c12033a381e41005915205ea9fedaa2349f5467fa7016b", ""}
	pgWinTxzSHA    = "2456fe3f7b6a43a265b9b7220c575d2e4ef862720025d3990214e4bd02c3e1d1"
	gradle8Spec    = artifactSpec{"gradle-8.14.3", "https://downloads.gradle.org/distributions/gradle-8.14.3-bin.zip", "bd71102213493060956ec229d946beee57158dbd89d0e62b91bca0fa2c5f3531", "gradle-8.14.3/"}
	gradle9Spec    = artifactSpec{"gradle-9.2.1", "https://downloads.gradle.org/distributions/gradle-9.2.1-bin.zip", "72f44c9f8ebcb1af43838f45ee5c4aa9c5444898b3468ab3f4af7b6076c5bc3f", "gradle-9.2.1/"}
	h2JDBCSpec     = artifactSpec{"h2-2.3.232.jar", "https://repo.maven.apache.org/maven2/com/h2database/h2/2.3.232/h2-2.3.232.jar", "8dae62d22db8982c3dcb3826edb9c727c5d302063a67eef7d63d82de401f07d3", ""}
	sqliteJDBCSpec = artifactSpec{"sqlite-jdbc-3.49.1.0.jar", "https://repo.maven.apache.org/maven2/org/xerial/sqlite-jdbc/3.49.1.0/sqlite-jdbc-3.49.1.0.jar", "5c8609d2ca341deb8c6f71778974b5ba4995c7d32d7c7c89d9392a3e72c39291", ""}
	slf4jAPISpec   = artifactSpec{"slf4j-api-2.0.17.jar", "https://repo.maven.apache.org/maven2/org/slf4j/slf4j-api/2.0.17/slf4j-api-2.0.17.jar", "7b751d952061954d5abfed7181c1f645d336091b679891591d63329c622eb832", ""}
)
