package detect

import "testing"

func FuzzSQLDestructiveDetection(f *testing.F) {
	seeds := []string{
		"DELETE FROM visits WHERE id IN (",
		"DELETE FROM visits WHERE (",
		"DELETE FROM visits WHERE 1=(",
		"DELETE FROM visits WHERE 1=1 OR id=3;",
		"DELETE FROM visits WHERE 1/2=0;",
		"DELETE FROM visits WHERE 0.1+0.2=0.3;",
		"DELETE FROM visits WHERE 9007199254740992<>9007199254740993;",
		"WITH a AS (",
		"WITH a(x AS (DELETE FROM visits",
		"EXPLAIN (ANALYZE",
		"DELETE FROM visits WHERE ((((((((((((((((((((((((((((((((((",
		"DELETE FROM visits WHERE CASE WHEN 1=1 THEN ( ELSE",
		"DELETE FROM visits WHERE 1/0 = 1 OR 1%0 = 0;",
		"DELETE FROM visits WHERE 99999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999999 = 1;",
		"DELETE FROM visits WHERE NOT (1 IN (1, (",
		"DELETE FROM visits WHERE (1=1) IS",
		"DELETE FROM visits WHERE 1::int(",
		"SELECT '/api/*'; DROP TABLE t;",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	dialects := []string{"mysql", "postgresql", "sqlite", "h2"}
	f.Fuzz(func(t *testing.T, input string) {
		for _, d := range dialects {
			for _, stmt := range sqlStatements(input, d) {
				_ = isDestructiveSQL(stmt, d)
				_ = matchDBStmt(stmt, d)
			}
		}
		_ = rewriteMySQLCreateDB(input)
	})
}
