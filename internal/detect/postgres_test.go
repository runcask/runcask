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

func TestUnconditionalDeleteDetection(t *testing.T) {
	cases := []struct {
		name        string
		db          string
		sql         string
		destructive bool
	}{
		{"mysql_unconditional_delete", "mysql", "DELETE FROM visits;\n", true},
		{"sqlite_unconditional_delete", "sqlite", "DELETE FROM visits;\n", true},
		{"pg_unconditional_delete", "postgresql", "DELETE FROM ONLY public.visits RETURNING id;\n", true},
		{"h2_unconditional_delete", "h2", "DELETE FROM \"visits\";\n", true},
		{"mysql_modifiers_unconditional", "mysql", "DELETE LOW_PRIORITY QUICK IGNORE FROM shop.visits;\n", true},
		{"table_named_where", "postgresql", "DELETE FROM \"where\";\n", true},
		{"cte_with_inner_where_but_unconditional_delete", "postgresql", "WITH old AS (SELECT id FROM logs WHERE age > 30) DELETE FROM visits;\n", true},
		{"pg_data_modifying_cte_unconditional_delete", "postgresql", "WITH gone AS (\n    DELETE FROM visits RETURNING id\n)\nINSERT INTO archived\nSELECT id FROM gone;\n", true},
		{"pg_data_modifying_cte_conditional_delete", "postgresql", "WITH gone AS (\n    DELETE FROM visits WHERE id = 1 RETURNING id\n)\nINSERT INTO archived\nSELECT id FROM gone;\n", false},
		{"pg_data_modifying_cte_second_cte_tautology", "postgresql", "WITH a AS (SELECT 1), b AS (DELETE FROM visits WHERE TRUE RETURNING id) SELECT * FROM b;\n", true},
		{"pg_nested_data_modifying_cte", "postgresql", "WITH outer_cte AS (WITH inner_cte AS (DELETE FROM visits RETURNING id) SELECT * FROM inner_cte) SELECT * FROM outer_cte;\n", true},
		{"explain_analyze_delete", "postgresql", "EXPLAIN ANALYZE DELETE FROM visits;\n", true},
		{"explain_analyze_verbose_delete", "postgresql", "EXPLAIN ANALYZE VERBOSE DELETE FROM visits;\n", true},
		{"explain_verbose_analyze_delete", "postgresql", "EXPLAIN VERBOSE ANALYZE DELETE FROM visits;\n", true},
		{"explain_analyse_verbose_delete", "postgresql", "EXPLAIN ANALYSE VERBOSE DELETE FROM visits;\n", true},
		{"explain_analyze_format_tree_delete", "mysql", "EXPLAIN ANALYZE FORMAT=TREE DELETE FROM visits;\n", true},
		{"explain_verbose_only_delete", "postgresql", "EXPLAIN VERBOSE DELETE FROM visits;\n", false},
		{"explain_analyze_false_delete", "postgresql", "EXPLAIN (ANALYZE FALSE) DELETE FROM visits;\n", false},
		{"explain_only_delete", "postgresql", "EXPLAIN DELETE FROM visits;\n", false},
		{"tautology_where_1_eq_1", "mysql", "DELETE FROM visits WHERE 1 = 1;\n", true},
		{"tautology_where_1", "mysql", "DELETE FROM visits WHERE 1;\n", true},
		{"tautology_where_true", "postgresql", "DELETE FROM visits WHERE (TRUE);\n", true},
		// Codex v1.5.5 reproducers: OR tautologies & boolean expressions
		{"tautology_where_1_eq_1_or_id", "postgresql", "DELETE FROM visits WHERE 1=1 OR id=3;\n", true},
		{"tautology_where_true_or_id", "postgresql", "DELETE FROM visits WHERE TRUE OR id=7;\n", true},
		{"tautology_where_id_or_1_eq_1", "postgresql", "DELETE FROM visits WHERE id=7 OR 1=1;\n", true},
		{"tautology_where_id_or_not_false", "postgresql", "DELETE FROM visits WHERE id=7 OR NOT FALSE;\n", true},
		{"tautology_where_arithmetic_or", "mysql", "DELETE FROM visits WHERE id=7 OR (1 + 1 = 2);\n", true},
		{"tautology_where_inequality_or", "sqlite", "DELETE FROM visits WHERE id=7 OR 2 > 1;\n", true},
		{"tautology_where_between_or_true", "postgresql", "DELETE FROM visits WHERE id BETWEEN 1 AND 10 OR 1<>2;\n", true},
		{"tautology_where_json_or_true", "postgresql", "DELETE FROM visits WHERE meta->>'k' = 'v' OR TRUE;\n", true},
		{"tautology_where_pg_cast_or", "postgresql", "DELETE FROM visits WHERE id=7 OR 1::int = 1;\n", true},
		{"tautology_where_not_1_eq_2", "postgresql", "DELETE FROM visits WHERE NOT (1 = 2);\n", true},
		{"tautology_where_in_const", "postgresql", "DELETE FROM visits WHERE 1 IN (1, 2) OR id = 9;\n", true},
		// Codex v1.5.6 reproducers: dialect-aware exact arithmetic & integer division
		{"pg_int_div_zero_true", "postgresql", "DELETE FROM visits WHERE 1/2 = 0;\n", true},
		{"pg_int_div_half_false", "postgresql", "DELETE FROM visits WHERE 1/2 = 0.5;\n", false},
		{"sqlite_int_div_zero_true", "sqlite", "DELETE FROM visits WHERE 1/2 = 0;\n", true},
		{"h2_int_div_zero_true", "h2", "DELETE FROM visits WHERE 1/2 = 0;\n", true},
		{"mysql_slash_decimal_div_half_true", "mysql", "DELETE FROM visits WHERE 1/2 = 0.5;\n", true},
		{"mysql_slash_decimal_div_zero_false", "mysql", "DELETE FROM visits WHERE 1/2 = 0;\n", false},
		{"mysql_keyword_div_zero_true", "mysql", "DELETE FROM visits WHERE 1 DIV 2 = 0;\n", true},
		{"exact_decimal_0_1_plus_0_2_eq_0_3", "postgresql", "DELETE FROM visits WHERE 0.1 + 0.2 = 0.3;\n", true},
		{"exact_bigint_beyond_float64_precision", "postgresql", "DELETE FROM visits WHERE 9007199254740992 <> 9007199254740993;\n", true},
		{"exact_pg_numeric_cast_div", "postgresql", "DELETE FROM visits WHERE 1::numeric / 2 = 0.5;\n", true},
		{"repeating_decimal_non_terminating_conservative", "postgresql", "DELETE FROM visits WHERE 1.0/3.0 = 0.3333;\n", false},
		// Codex v1.5.6 crash reproducers: unclosed/incomplete parentheses must NEVER panic!
		{"incomplete_unclosed_in_paren", "postgresql", "DELETE FROM visits WHERE id IN (\n", false},
		{"incomplete_unclosed_where_paren", "postgresql", "DELETE FROM visits WHERE (\n", false},
		{"incomplete_unclosed_rhs_paren", "postgresql", "DELETE FROM visits WHERE 1=(\n", false},
		{"incomplete_unclosed_with_paren", "postgresql", "WITH a AS (\n", false},
		{"incomplete_unclosed_explain_paren", "postgresql", "EXPLAIN (ANALYZE\n", false},
		{"conditional_delete_where", "mysql", "DELETE FROM visits WHERE id = 1;\n", false},
		{"conditional_or_two_filters", "postgresql", "DELETE FROM visits WHERE id = 1 OR id = 2;\n", false},
		{"conditional_string_eq_string_not_tautology", "postgresql", "DELETE FROM visits WHERE 'a' = 'b';\n", false},
		{"conditional_false_or_filter", "postgresql", "DELETE FROM visits WHERE FALSE OR id = 7;\n", false},
		{"conditional_null_eq_null", "postgresql", "DELETE FROM visits WHERE NULL = NULL;\n", false},
		{"conditional_1_eq_2", "postgresql", "DELETE FROM visits WHERE 1 = 2;\n", false},
		{"sqlite_conditional_delete", "sqlite", "DELETE FROM visits WHERE created_at < '2026-01-01';\n", false},
		{"cte_with_conditional_delete", "postgresql", "WITH old AS (SELECT id FROM logs) DELETE FROM visits WHERE id IN (SELECT id FROM old);\n", false},
		{"cte_named_delete_not_a_delete", "postgresql", "WITH delete AS (SELECT 1) SELECT * FROM delete;\n", false},
		{"where_1_eq_1_with_real_filter", "mysql", "DELETE FROM visits WHERE 1 = 1 AND status = 'archived';\n", false},
		{"delete_inside_string_literal", "sqlite", "SELECT 'DELETE FROM visits';\n", false},
		{"delete_inside_comment", "mysql", "-- DELETE FROM visits;\nSELECT 1;\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := projectFixture(t, map[string]string{
				"build.gradle": "plugins { id 'application' }\n",
				"init.sql":     tc.sql,
			})
			o := Choices{Framework: "http", DB: tc.db, Database: "shop", SQL: "init.sql"}
			prev, _, err := PreviewSQL(root, o)
			if err != nil {
				t.Fatalf("PreviewSQL failed: %v", err)
			}
			if len(prev.Steps) != 1 {
				t.Fatalf("expected 1 step, got %d", len(prev.Steps))
			}
			if prev.Steps[0].Reset != tc.destructive {
				t.Fatalf("PreviewSQL Reset=%t, want %t for SQL:\n%s", prev.Steps[0].Reset, tc.destructive, tc.sql)
			}
			proj := Inspect(root, o)
			hasWarn := false
			for _, f := range proj.Findings {
				if f.Code == "SQL_RESET" {
					hasWarn = true
				}
			}
			if hasWarn != tc.destructive {
				t.Fatalf("Inspect SQL_RESET warning=%t, want %t (findings=%+v)", hasWarn, tc.destructive, proj.Findings)
			}
		})
	}
}
