package build

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runcask/internal/disk"
	"strings"
	"testing"
)

func TestDiagnose(t *testing.T) {
	for _, item := range [][2]string{
		{"PKIX path building failed", "TLS"}, {"Remote host terminated the handshake", "TLS"}, {"Cannot access repo in offline mode", "CACHE"}, {"release version 21 not supported", "JDK"}, {"Unexpected problem", "BUILD"}, {"Could not resolve plugin: 401 Unauthorized", "AUTH"}, {"npm ERR! ERESOLVE", "PEER"}, {"compilation failure", "COMPILE"}, {"Task 'bootJar' not found", "TASK"},
	} {
		ctx := context.Background()
		cmd := exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$1" >&2; exit 1`, "test", "private-sample-marker "+item[0])
		err := runCommand(ctx, cmd, "MAVEN")
		var d *Diagnosis
		if !errors.As(err, &d) || d.Code != item[1] || strings.Contains(d.Error(), "private-sample-marker") {
			t.Errorf("%s: %v", item[1], err)
		}
	}
}

func TestLaunchPrivacy(t *testing.T) {
	for input, want := range map[string]string{"Caused by: NoSuchBeanException": "BEAN", "Address already in use": "PORT", "Communications link failure": "DATABASE", "RedisConnectionException": "REDIS", "NoClassDefFoundError": "CLASSPATH"} {
		cmd := exec.Command("unused")
		finish := WatchStartup(cmd)
		cmd.Stdout.Write([]byte("sensitive-sample " + input))
		var d *Diagnosis
		e := finish(errors.New("JAVA_EXIT"))
		if !errors.As(e, &d) || d.Code != want || strings.Contains(e.Error(), "sensitive-sample") {
			t.Fatal(e)
		}
	}
}

func TestDiagnosticLogBoundedAndPrivate(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "last-diagnostic.log")
	script := `printf '%s\n' \
		"jdbc:mysql://root:SuperSecret99@127.0.0.1:3306/app" \
		'SPRING_APPLICATION_JSON={"spring.datasource.password":"dbpass123"}' \
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.secretpayload" \
		"password=mySecretVal123" \
		'password=${DB_PASSWORD}' \
		"token=ghp_abcdefghijklmnopqrstuvwxyz123456" \
		"-----BEGIN RSA PRIVATE KEY-----" \
		"MIIEpAIBAAKCAQEAsecretkeymaterial" \
		"-----END RSA PRIVATE KEY-----" \
		"compilation failure at Foo.java:42" >&2; exit 1`
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	err := runCommandLog(t.Context(), cmd, "MAVEN", logPath)
	var d *Diagnosis
	if !errors.As(err, &d) || d.Code != "COMPILE" || strings.Contains(d.Error(), "SuperSecret99") {
		t.Fatalf("unexpected diagnosis: %v", err)
	}
	if err := disk.CheckPrivateFile(logPath); err != nil {
		t.Fatalf("expected owner-only private log file: %v", err)
	}
	raw, e := os.ReadFile(logPath)
	if e != nil {
		t.Fatal(e)
	}
	text := string(raw)
	for _, secret := range []string{"SuperSecret99", "dbpass123", "secretpayload", "mySecretVal123", "ghp_abcdefghijklmnopqrstuvwxyz123456", "MIIEpAIBAAKCAQEAsecretkeymaterial"} {
		if strings.Contains(text, secret) {
			t.Fatalf("diagnostic log leaked secret %q", secret)
		}
	}
	for _, want := range []string{"[REDACTED]", "[已脱敏: 私钥内容]", "${DB_PASSWORD}", "compilation failure at Foo.java:42"} {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostic log missing expected content %q", want)
		}
	}
	ResetDiagnosticLog(logPath)
	if _, e := os.Lstat(logPath); !os.IsNotExist(e) {
		t.Fatal("expected reset to remove log")
	}
	// Verify head + tail retention keeps BOTH opening context AND final error while bounding size,
	// and discards output after startup finishes.
	startCmd := exec.Command("unused")
	finish := WatchStartupLog(startCmd, logPath)
	_, _ = startCmd.Stdout.Write([]byte("HEAD_OPENING_MARKER\n"))
	line := []byte(strings.Repeat("X", 1023) + "\n")
	for range 800 {
		_, _ = startCmd.Stdout.Write(line)
	}
	_, _ = startCmd.Stdout.Write([]byte("TAIL_FINAL_STACKTRACE_MARKER\n"))
	_ = finish(errors.New("JAVA_EXIT"))
	_, _ = startCmd.Stdout.Write([]byte("AFTER_STARTUP_MARKER\n"))
	capped, e := os.ReadFile(logPath)
	if e != nil {
		t.Fatal(e)
	}
	cappedText := string(capped)
	if len(capped) > diagLogLimit+512 ||
		!strings.Contains(cappedText, "HEAD_OPENING_MARKER") ||
		!strings.Contains(cappedText, "TAIL_FINAL_STACKTRACE_MARKER") ||
		!strings.Contains(cappedText, "已省略中间") ||
		strings.Contains(cappedText, "AFTER_STARTUP_MARKER") {
		t.Fatalf("unexpected head+tail log len=%d head=%v tail=%v omitted=%v", len(capped), strings.Contains(cappedText, "HEAD_OPENING_MARKER"), strings.Contains(cappedText, "TAIL_FINAL_STACKTRACE_MARKER"), strings.Contains(cappedText, "已省略中间"))
	}
	// Refuse symlink targets.
	target := filepath.Join(dir, "real.txt")
	if e := os.WriteFile(target, []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(dir, "link.log")
	if e := os.Symlink(target, link); e == nil {
		cmd2 := exec.CommandContext(t.Context(), "sh", "-c", `echo leaked >&2; exit 1`)
		_ = runCommandLog(t.Context(), cmd2, "MAVEN", link)
		if b, _ := os.ReadFile(target); string(b) != "keep" {
			t.Fatal("wrote through diagnostic log symlink")
		}
	}
}

func TestDiagnosticLogRedactsJVMAndCLISecrets(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "cli-redact.log")
	script := `printf '%s\n' \
		"mvn -Dspring.datasource.password=SpringPass01 -Dpassword=JvmDirectPass02 -Dtoken=JvmDirectTok03 -Dpwd=JvmPwd04" \
		"mvn -Djavax.net.ssl.keyStorePassword=KeyStorePass05 -Dhttp.proxyPassword=ProxyPass06 -PsigningPassword=GradlePass07" \
		'mvn "-Dpassword=Quoted Space Pass08" --password CliSpacePass09 --token CliSpaceTok10 --offline' \
		'mvn --password="CliEqPass11" --api-key CliApiKey12 -storepass StorePass13 -keypass KeyPass14' \
		'mvn -Dpassword=${DB_PASSWORD} -Dtoken=${API_TOKEN:} -Dsecret=${SECRET_VAL:DefaultLeak15}' \
		'mvn -Dpassword= -Dfile.encoding=UTF-8' \
		'<password>MavenXmlPass16</password>' \
		'{"dbPassword":"CamelPass17","apiKey":"CamelKey18"}' \
		"compilation failure at App.java:10" >&2; exit 1`
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	_ = runCommandLog(t.Context(), cmd, "MAVEN", logPath)
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	leaked := []string{
		"SpringPass01", "JvmDirectPass02", "JvmDirectTok03", "JvmPwd04",
		"KeyStorePass05", "ProxyPass06", "GradlePass07", "Quoted Space Pass08",
		"CliSpacePass09", "CliSpaceTok10", "CliEqPass11", "CliApiKey12",
		"StorePass13", "KeyPass14", "DefaultLeak15", "MavenXmlPass16",
		"CamelPass17", "CamelKey18",
	}
	for _, secret := range leaked {
		if strings.Contains(text, secret) {
			t.Fatalf("diagnostic log leaked CLI/JVM secret %q in:\n%s", secret, text)
		}
	}
	kept := []string{
		"${DB_PASSWORD}",
		"${API_TOKEN:}",
		"--offline",
		"-Dfile.encoding=UTF-8",
		"compilation failure at App.java:10",
	}
	for _, want := range kept {
		if !strings.Contains(text, want) {
			t.Fatalf("diagnostic log over-redacted expected text %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "[REDACTED]]") {
		t.Fatalf("double-redaction corrupted bracket in:\n%s", text)
	}
}

func TestDiagnosticLogRedactsSpecialCharactersInSecrets(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "special-redact.log")
	script := `printf '%s\n' \
		'mvn -Dpassword=prefix,TestMarkerD -Dtoken=prefix&TestMarkerE -Dpassword=prefix;TestMarkerF' \
		'mvn -Dpassword=a)b]c}d!TestMarkerG --password x,y;z&TestMarkerH --offline' \
		'MAVEN_OPTS="-Dpassword=foo,TestMarkerI -Dtoken=bar;TestMarkerJ"' \
		'jdbc:mysql://127.0.0.1:3306/app?password=QueryPass1&token=QueryTok2&useSSL=false' \
		'DB_PASSWORD=env,TestMarkerK;tail&more(in)mid' \
		'foo(password=InnerWrapPass) {secret=BraceWrapPass}' \
		'{"password":"json\"EscapedTestMarkerL","user":"alice"}' \
		'mvn "-Dpassword=quoted\"EscapedTestMarkerM,semi;amp&end"' \
		'failed running ` + "`-Dpassword=backtick,TestMarkerN`" + ` -DdbPwd=CamelPwdO' \
		'jdbc:mysql:replication://root:ReplPassP@127.0.0.1:3306/app socks5://u:ProxyPassQ@127.0.0.1:1080' \
		"compilation failure at Spec.java:7" >&2; exit 1`
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script)
	_ = runCommandLog(t.Context(), cmd, "MAVEN", logPath)
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{
		"TestMarkerD", "TestMarkerE", "TestMarkerF", "TestMarkerG",
		"TestMarkerH", "TestMarkerI", "TestMarkerJ", "TestMarkerK",
		"TestMarkerL", "TestMarkerM", "TestMarkerN", "CamelPwdO",
		"ReplPassP", "ProxyPassQ", "QueryPass1", "QueryTok2",
		"InnerWrapPass", "BraceWrapPass",
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("diagnostic log leaked special-char secret %q in:\n%s", secret, text)
		}
	}
	for _, keep := range []string{"--offline", "useSSL=false", `"user":"alice"`, "foo(password=[REDACTED])", "{secret=[REDACTED]}", "compilation failure at Spec.java:7"} {
		if !strings.Contains(text, keep) {
			t.Fatalf("diagnostic log over-redacted %q in:\n%s", keep, text)
		}
	}
}
