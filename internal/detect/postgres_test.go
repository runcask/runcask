package detect

import (
	"strings"
	"testing"
)

func TestPostgresDetection(t *testing.T) {
	r := projectFixture(t, map[string]string{"build.gradle": "plugins { id 'application' }", "src/main/resources/application.properties": "spring.datasource.url=jdbc:postgresql://localhost:5432/shop_db?ssl=false", "sql/init.sql": "CREATE TABLE visits(id INTEGER PRIMARY KEY);"})
	p := Scan(r)
	if !p.Ready() || !p.PostgreSQL() || p.MySQL() || p.Database != "shop_db" || !p.UsesJDBC() || len(p.Scripts) != 1 {
		t.Fatal(p)
	}
	for _, o := range []Choices{{DB: "mysql"}, {DB: "none"}, {Database: "postgres"}, {Database: strings.Repeat("a", 64)}, {DB: "h2"}} {
		if Inspect(r, o).Ready() {
			t.Fatal(o)
		}
	}
}
func TestSQLBlockCommentAndNaturalUseNotRejected(t *testing.T) {
	r := projectFixture(t, map[string]string{
		"build.gradle": "plugins { id 'application' }",
		"src/main/resources/application.properties": "spring.datasource.url=jdbc:postgresql://localhost:5432/shop_db",
		"sql/init.sql": "/*\n USE fake_db;\n CREATE DATABASE fake_db;\n*/\nCREATE TABLE notes(body TEXT);\nINSERT INTO notes VALUES ('line1\nuse default settings');\n",
	})
	p := Scan(r)
	if !p.Ready() || !p.PostgreSQL() || p.Database != "shop_db" {
		t.Fatalf("false positive on comment/prose USE: %+v", p.Findings)
	}
	files, e := ReadSQL(r, []string{"sql/init.sql"})
	if e != nil || strings.Contains(files[0].Text, "CREATE DATABASE IF NOT EXISTS fake_db") {
		t.Fatalf("rewrote CREATE DATABASE inside block comment: %v %q", e, files)
	}
	bad := projectFixture(t, map[string]string{
		"build.gradle": "plugins { id 'application' }",
		"src/main/resources/application.properties": "spring.datasource.url=jdbc:postgresql://localhost:5432/shop_db",
		"sql/init.sql": "USE other_db;\nCREATE TABLE t(id INT);\n",
	})
	if Scan(bad).Ready() {
		t.Fatal("real USE statement in PostgreSQL script was accepted")
	}
}
func TestSQLStringsDoNotMaskStatementsOrComments(t *testing.T) {
	// Codex reproducer 1: '/*' inside string literal must not open a block comment and hide SOURCE.
	r1 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "SELECT '/api/*';\nSOURCE missing.sql;\n",
	})
	if Scan(r1).Ready() {
		t.Fatal("string containing /* hid missing SOURCE file")
	}
	// Line comment containing /* must not open a block comment.
	r2 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "-- /* not a block comment\nSOURCE missing.sql;\n",
	})
	if Scan(r2).Ready() {
		t.Fatal("line comment containing /* hid missing SOURCE file")
	}
	// String containing '/*' and '*/' must not mask DROP TABLE or USE between/after them.
	r3 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "SELECT '/api/*';\nDROP TABLE users;\nSELECT '*/';\n",
	})
	p3 := Scan(r3)
	if !p3.Ready() || len(p3.Destructive) == 0 {
		t.Fatalf("DROP TABLE after string '/*' was missed: %+v", p3)
	}
	r4 := projectFixture(t, map[string]string{
		"build.gradle": "plugins { id 'application' }",
		"src/main/resources/application.properties": "spring.datasource.url=jdbc:postgresql://localhost:5432/shop_db",
		"sql/init.sql": "SELECT '/api/*'; USE other_db;\n",
	})
	if Scan(r4).Ready() {
		t.Fatal("USE statement on same line after string '/*' was missed")
	}
	// MySQL conditional executable comment /*!40000 DROP TABLE ... */ must still flag destructive SQL.
	r5 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "/*!40000 DROP TABLE IF EXISTS legacy */;\n",
	})
	if p5 := Scan(r5); !p5.Ready() || len(p5.Destructive) == 0 {
		t.Fatalf("MySQL conditional DROP TABLE was missed: %+v", p5)
	}
}

func TestSQLDialectSpecificLexing(t *testing.T) {
	pgFiles := func(sqlText string) map[string]string {
		return map[string]string{
			"build.gradle": "plugins { id 'application' }",
			"src/main/resources/application.properties": "spring.datasource.url=jdbc:postgresql://localhost:5432/shop_db",
			"sql/init.sql": sqlText,
		}
	}

	// 1. PostgreSQL #>> JSON operator must NOT start a line comment and hide DROP TABLE.
	p1 := Scan(projectFixture(t, pgFiles("SELECT data #>> '{a,b}' FROM items; DROP TABLE users;\n")))
	if !p1.Ready() || len(p1.Destructive) == 0 {
		t.Fatalf("PostgreSQL #>> hid same-line DROP TABLE: %+v", p1)
	}

	// 2. PostgreSQL double-quoted CREATE DATABASE must be detected and rejected.
	p2 := Scan(projectFixture(t, pgFiles(`CREATE DATABASE "other_db";`+"\n")))
	if p2.Ready() {
		t.Fatalf("PostgreSQL double-quoted CREATE DATABASE was not rejected: %+v", p2)
	}
	p2b := Scan(projectFixture(t, pgFiles(`CREATE DATABASE "my ""special"" db";`+"\n")))
	if p2b.Ready() {
		t.Fatalf("PostgreSQL escaped double-quoted CREATE DATABASE was not rejected: %+v", p2b)
	}

	// 3. PostgreSQL nested block comments must NOT produce false positives.
	p3 := Scan(projectFixture(t, pgFiles("/* outer /* inner */ DROP TABLE users; CREATE DATABASE \"evil\"; */\nCREATE TABLE visits(id INT);\n")))
	if !p3.Ready() || len(p3.Destructive) != 0 {
		t.Fatalf("PostgreSQL nested block comment caused false positive: %+v", p3)
	}

	// 4. PostgreSQL standard string 'C:\' must NOT escape closing quote (whereas E'C:\'' does).
	p4 := Scan(projectFixture(t, pgFiles("SELECT 'C:\\'; DROP TABLE users;\n")))
	if !p4.Ready() || len(p4.Destructive) == 0 {
		t.Fatalf("PostgreSQL backslash inside standard string hid DROP TABLE: %+v", p4)
	}
	p4e := Scan(projectFixture(t, pgFiles("SELECT E'C:\\'; DROP TABLE fake;';\nCREATE TABLE ok(id INT);\n")))
	if !p4e.Ready() || len(p4e.Destructive) != 0 {
		t.Fatalf("PostgreSQL E'...' escaped string caused false positive: %+v", p4e)
	}

	// 5. PostgreSQL /*!40000 ... */ is a plain block comment, NOT MySQL executable comment.
	p5 := Scan(projectFixture(t, pgFiles("/*!40000 DROP TABLE legacy */;\nCREATE TABLE ok(id INT);\n")))
	if !p5.Ready() || len(p5.Destructive) != 0 {
		t.Fatalf("PostgreSQL treated MySQL conditional comment as executable SQL: %+v", p5)
	}

	// 6. MySQL multiline double-quoted string containing DROP TABLE must NOT false positive.
	p6 := Scan(projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "INSERT INTO notes VALUES (\"first line\nDROP TABLE users;\nlast line\");\n",
	}))
	if !p6.Ready() || len(p6.Destructive) != 0 {
		t.Fatalf("MySQL multiline double-quoted string caused false positive: %+v", p6)
	}

	// 7. MySQL DROP TEMPORARY TABLE must be detected as destructive.
	p7 := Scan(projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "DROP TEMPORARY TABLE IF EXISTS tmp_orders;\n",
	}))
	if !p7.Ready() || len(p7.Destructive) == 0 {
		t.Fatalf("MySQL DROP TEMPORARY TABLE was missed: %+v", p7)
	}

	// 8. MySQL non-nested block comments: first */ closes comment so trailing DROP TABLE is detected.
	p8 := Scan(projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "/* outer /* inner */ DROP TABLE users;\n",
	}))
	if !p8.Ready() || len(p8.Destructive) == 0 {
		t.Fatalf("MySQL non-nested block comment missed trailing DROP TABLE: %+v", p8)
	}

	// 9. SQLite and H2 dialect checks: '#' is not comment; H2 supports nested block comments; PreviewSQL matches Scan.
	rSqlite := projectFixture(t, map[string]string{
		"build.gradle": "plugins { id 'application' }",
		"src/main/resources/application.properties": "spring.datasource.url=jdbc:sqlite:demo.db",
		"sql/init.sql": "CREATE TABLE t(id INT);\nDROP TEMP TABLE IF EXISTS t2;\n",
	})
	pSqlite := Scan(rSqlite)
	if !pSqlite.Ready() || len(pSqlite.Destructive) == 0 {
		t.Fatalf("SQLite DROP TEMP TABLE was missed: %+v", pSqlite)
	}
	prev, _, err := PreviewSQL(rSqlite, Choices{DB: "sqlite"})
	if err != nil || len(prev.Steps) != 1 || !prev.Steps[0].Reset || prev.Steps[0].Creates != 1 {
		t.Fatalf("PreviewSQL mismatch on SQLite: %+v err=%v", prev, err)
	}

	rH2 := projectFixture(t, map[string]string{
		"build.gradle": "plugins { id 'application' }",
		"src/main/resources/application.properties": "spring.datasource.url=jdbc:h2:file:./demo",
		"sql/init.sql": "/* outer /* inner */ DROP TABLE fake; */\nCREATE TABLE visits(id INT);\n",
	})
	pH2 := Scan(rH2)
	if !pH2.Ready() || len(pH2.Destructive) != 0 {
		t.Fatalf("H2 nested block comment caused false positive: %+v", pH2)
	}
	prevH2, _, err := PreviewSQL(rH2, Choices{DB: "h2"})
	if err != nil || len(prevH2.Steps) != 1 || prevH2.Steps[0].Reset {
		t.Fatalf("PreviewSQL false positive on H2 nested comment: %+v err=%v", prevH2, err)
	}

	// 10. Codex 1.5.3 reproducer 1: MySQL "--" without trailing whitespace/control char is NOT a comment!
	rDash := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "SELECT 5--2; DROP TABLE visits;\n",
	})
	pDash := Scan(rDash)
	if !pDash.Ready() || len(pDash.Destructive) == 0 {
		t.Fatalf("MySQL SELECT 5--2 hid same-line DROP TABLE: %+v", pDash)
	}
	prevDash, _, err := PreviewSQL(rDash, Choices{DB: "mysql"})
	if err != nil || len(prevDash.Steps) != 1 || !prevDash.Steps[0].Reset {
		t.Fatalf("PreviewSQL missed DROP TABLE after MySQL 5--2: %+v err=%v", prevDash, err)
	}
	// Whereas in PostgreSQL, "--2" IS a valid line comment, so same-line DROP TABLE is commented out.
	pPgDash := Scan(projectFixture(t, pgFiles("SELECT 5--2; DROP TABLE visits;\nCREATE TABLE ok(id INT);\n")))
	if !pPgDash.Ready() || len(pPgDash.Destructive) != 0 {
		t.Fatalf("PostgreSQL --2 comment caused false positive: %+v", pPgDash)
	}

	// 11. Codex 1.5.3 reproducer 3: MySQL CREATE SCHEMA / CREATE DATABASE rewrite with tabs, newlines, comments.
	rCreate := projectFixture(t, map[string]string{
		"pom.xml": "<project/>",
		"sql/init.sql": strings.Join([]string{
			"CREATE SCHEMA shop;",
			"CREATE DATABASE shop;",
			"CREATE SCHEMA IF NOT EXISTS shop;",
			"CREATE DATABASE IF\tNOT EXISTS shop;",
			"CREATE\n\tDATABASE\n\tshop;",
			"CREATE DATABASE IF\nNOT\tEXISTS shop;",
			"/* CREATE SCHEMA fake; */",
			"SELECT 'CREATE DATABASE fake;';",
		}, "\n") + "\n",
	})
	files, err := ReadSQLKind(rCreate, "mysql", []string{"sql/init.sql"})
	if err != nil || len(files) != 1 {
		t.Fatalf("ReadSQLKind mysql create rewrite failed: %v %+v", err, files)
	}
	got := files[0].Text
	for _, want := range []string{
		"CREATE SCHEMA IF NOT EXISTS shop;",
		"CREATE DATABASE IF NOT EXISTS shop;",
		"CREATE DATABASE IF\tNOT EXISTS shop;",
		"CREATE\n\tDATABASE IF NOT EXISTS\n\tshop;",
		"CREATE DATABASE IF\nNOT\tEXISTS shop;",
		"/* CREATE SCHEMA fake; */",
		"SELECT 'CREATE DATABASE fake;';",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rewritten SQL missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "IF NOT EXISTS IF") {
		t.Fatalf("duplicated IF NOT EXISTS in:\n%s", got)
	}

	// 12. Red-team check: comment-prefixed SOURCE / same-line ; SOURCE must not bypass validation.
	rHiddenSrc1 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "/* lead */ SOURCE missing.sql;\n",
	})
	if Scan(rHiddenSrc1).Ready() {
		t.Fatal("comment-prefixed missing SOURCE bypassed check")
	}
	rHiddenSrc2 := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "SELECT 1; SOURCE missing.sql;\n",
	})
	if Scan(rHiddenSrc2).Ready() {
		t.Fatal("same-line ; SOURCE bypassed check")
	}

	// 13. Red-team check: no-space quoted identifiers in CREATE DATABASE / USE must still be detected.
	if Scan(projectFixture(t, pgFiles(`CREATE DATABASE"evil_db";`+"\n"))).Ready() {
		t.Fatal("PostgreSQL CREATE DATABASE\"evil_db\" without space bypassed check")
	}
	rNoSpaceMySQL := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "CREATE SCHEMA`shop`;\nUSE`other_db`;\n",
	})
	if Scan(rNoSpaceMySQL).Ready() {
		t.Fatal("MySQL conflicting CREATE SCHEMA`shop` / USE`other_db` without space bypassed check")
	}
	rNoSpaceRewrite := projectFixture(t, map[string]string{
		"pom.xml":      "<project/>",
		"sql/init.sql": "CREATE SCHEMA`shop`;\n",
	})
	rewritten, err := ReadSQLKind(rNoSpaceRewrite, "mysql", []string{"sql/init.sql"})
	if err != nil || len(rewritten) != 1 || !strings.Contains(rewritten[0].Text, "CREATE SCHEMA IF NOT EXISTS `shop`;") {
		t.Fatalf("expected clean IF NOT EXISTS rewrite for no-space backtick schema, got %v %+v", err, rewritten)
	}
}
