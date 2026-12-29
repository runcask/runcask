package detect

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	numberedMigration = regexp.MustCompile(`^V[1-9][0-9]{0,8}__.+\.sql$`)
	jdbcDB            = regexp.MustCompile(`(?i)jdbc:(?:postgresql|mysql)://[^/\s]+/([a-zA-Z][a-zA-Z0-9_-]*)`)
	stmtDrop          = regexp.MustCompile(`(?i)^\s*(?:drop\s+(?:(?:temporary|temp)\s+)?table|drop\s+(?:database|schema)|truncate)\b`)
	stmtCreate        = regexp.MustCompile(`(?i)^\s*create\s+(?:or\s+replace\s+)?(?:(?:temporary|temp|unlogged|global\s+temporary|local\s+temporary)\s+)?table\b`)
	stmtInsert        = regexp.MustCompile(`(?i)^\s*(?:insert\s+(?:(?:ignore|or\s+(?:abort|fail|ignore|replace|rollback))?\s+)?|replace\s+)into\b`)
)

type sqlTok struct {
	upper  string
	quoted bool
	depth  int
}

func tokenizeSQLStmt(stmt string) []sqlTok {
	var toks []sqlTok
	depth := 0
	for i := 0; i < len(stmt); {
		c := stmt[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if c == '(' {
			toks = append(toks, sqlTok{upper: "(", depth: depth})
			depth++
			i++
			continue
		}
		if c == ')' {
			if depth > 0 {
				depth--
			}
			toks = append(toks, sqlTok{upper: ")", depth: depth})
			i++
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			q := c
			i++
			for i < len(stmt) {
				if stmt[i] == q {
					if i+1 < len(stmt) && stmt[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			toks = append(toks, sqlTok{quoted: true, depth: depth})
			continue
		}
		if c == '[' {
			i++
			for i < len(stmt) && stmt[i] != ']' {
				i++
			}
			if i < len(stmt) {
				i++
			}
			toks = append(toks, sqlTok{quoted: true, depth: depth})
			continue
		}
		if isSQLIdentByte(c) {
			start := i
			i++
			for i < len(stmt) && isSQLIdentByte(stmt[i]) {
				i++
			}
			toks = append(toks, sqlTok{upper: strings.ToUpper(stmt[start:i]), depth: depth})
			continue
		}
		toks = append(toks, sqlTok{upper: stmt[i : i+1], depth: depth})
		i++
	}
	return toks
}

func isSQLNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isAlwaysTruePredicate(pred []sqlTok) bool {
	for len(pred) >= 2 && !pred[0].quoted && pred[0].upper == "(" && !pred[len(pred)-1].quoted && pred[len(pred)-1].upper == ")" {
		base := pred[0].depth
		matched := true
		for i := 1; i < len(pred)-1; i++ {
			if pred[i].depth <= base {
				matched = false
				break
			}
		}
		if !matched {
			break
		}
		pred = pred[1 : len(pred)-1]
	}
	if len(pred) == 1 && !pred[0].quoted && (pred[0].upper == "TRUE" || (isSQLNumericLiteral(pred[0].upper) && strings.TrimLeft(pred[0].upper, "0") != "")) {
		return true
	}
	if len(pred) == 3 && !pred[0].quoted && !pred[1].quoted && !pred[2].quoted &&
		pred[1].upper == "=" && pred[0].upper == pred[2].upper && isSQLNumericLiteral(pred[0].upper) {
		return true
	}
	return false
}

func skipParenGroup(toks []sqlTok, i int) int {
	if i >= len(toks) || toks[i].quoted || toks[i].upper != "(" {
		return i
	}
	base := toks[i].depth
	i++
	for i < len(toks) {
		if !toks[i].quoted && toks[i].upper == ")" && toks[i].depth == base {
			return i + 1
		}
		i++
	}
	return i
}

// isUnconditionalDelete reports whether a comment-stripped, string-blanked top-level SQL
// statement is a DELETE (including WITH ... DELETE, PostgreSQL data-modifying CTEs like
// WITH gone AS (DELETE FROM t RETURNING id) INSERT ..., and EXPLAIN ANALYZE DELETE ...)
// that clears an entire table without a filtering WHERE condition (or with a trivial tautology).
func isUnconditionalDelete(stmt string) bool {
	toks := tokenizeSQLStmt(stmt)
	return isUnconditionalDeleteTokens(toks, 0)
}

func isUnconditionalDeleteTokens(toks []sqlTok, baseDepth int) bool {
	// Trim outer wrapping parentheses when a full subquery/statement is parenthesized.
	for len(toks) >= 2 && !toks[0].quoted && toks[0].depth == baseDepth && toks[0].upper == "(" &&
		!toks[len(toks)-1].quoted && toks[len(toks)-1].depth == baseDepth && toks[len(toks)-1].upper == ")" {
		if skipParenGroup(toks, 0) != len(toks) {
			break
		}
		toks = toks[1 : len(toks)-1]
		baseDepth++
	}
	if len(toks) == 0 {
		return false
	}

	// EXPLAIN ANALYZE [VERBOSE] / EXPLAIN (ANALYZE ...) executes the underlying statement in PostgreSQL/MySQL.
	if !toks[0].quoted && toks[0].depth == baseDepth && toks[0].upper == "EXPLAIN" {
		i := 1
		executes := false
		if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "(" {
			end := skipParenGroup(toks, i)
			for k := i + 1; k < end-1; k++ {
				if !toks[k].quoted && (toks[k].upper == "ANALYZE" || toks[k].upper == "ANALYSE") {
					executes = true
					// EXPLAIN (ANALYZE FALSE) does not execute.
					if k+1 < end-1 && !toks[k+1].quoted && (toks[k+1].upper == "FALSE" || toks[k+1].upper == "OFF" || toks[k+1].upper == "0") {
						executes = false
					}
				}
			}
			i = end
		} else {
			for i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth {
				switch toks[i].upper {
				case "ANALYZE", "ANALYSE":
					executes = true
					i++
				case "VERBOSE", "EXTENDED", "PARTITIONS", "QUERY", "PLAN":
					i++
				case "FORMAT":
					i++
					if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "=" {
						i++
					}
					if i < len(toks) && toks[i].depth == baseDepth {
						i++
					}
				default:
					goto explainDone
				}
			}
		}
	explainDone:
		if executes && i < len(toks) {
			return isUnconditionalDeleteTokens(toks[i:], baseDepth)
		}
		return false
	}

	if !toks[0].quoted && toks[0].depth == baseDepth && toks[0].upper == "WITH" {
		i := 1
		if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "RECURSIVE" {
			i++
		}
		for i < len(toks) {
			i++ // CTE name
			if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "(" {
				i = skipParenGroup(toks, i)
			}
			if i >= len(toks) || toks[i].quoted || toks[i].depth != baseDepth || toks[i].upper != "AS" {
				return false
			}
			i++
			if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "NOT" {
				i++
			}
			if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "MATERIALIZED" {
				i++
			}
			if i >= len(toks) || toks[i].quoted || toks[i].depth != baseDepth || toks[i].upper != "(" {
				return false
			}
			bodyEnd := skipParenGroup(toks, i)
			if bodyEnd > i+2 {
				if isUnconditionalDeleteTokens(toks[i+1:bodyEnd-1], baseDepth+1) {
					return true
				}
			}
			i = bodyEnd
			if i < len(toks) && !toks[i].quoted && toks[i].depth == baseDepth && toks[i].upper == "," {
				i++
				continue
			}
			break
		}
		if i < len(toks) {
			return isUnconditionalDeleteTokens(toks[i:], baseDepth)
		}
		return false
	}

	if toks[0].quoted || toks[0].depth != baseDepth || toks[0].upper != "DELETE" {
		return false
	}
	whereIdx := -1
	for j := 1; j < len(toks); j++ {
		if !toks[j].quoted && toks[j].depth == baseDepth && toks[j].upper == "WHERE" {
			whereIdx = j
			break
		}
	}
	if whereIdx < 0 {
		return true
	}
	end := len(toks)
	for j := whereIdx + 1; j < len(toks); j++ {
		if !toks[j].quoted && toks[j].depth == baseDepth {
			switch toks[j].upper {
			case "ORDER", "LIMIT", "OFFSET", "RETURNING", ";":
				end = j
			}
		}
		if end != len(toks) {
			break
		}
	}
	return isAlwaysTruePredicate(toks[whereIdx+1 : end])
}

func isDestructiveSQL(stmt string) bool {
	return stmtDrop.MatchString(stmt) || isUnconditionalDelete(stmt)
}

func consumeSQLKeyword(s, kw string) (string, bool) {
	s = strings.TrimLeft(s, " \t\r\n")
	if len(s) < len(kw) || !strings.EqualFold(s[:len(kw)], kw) {
		return "", false
	}
	rest := s[len(kw):]
	if rest != "" && isSQLIdentByte(rest[0]) {
		return "", false
	}
	return rest, true
}

func parseSQLIdent(s string) (name, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t\r\n")
	if s == "" {
		return "", "", false
	}
	switch s[0] {
	case '"', '`':
		q := s[0]
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == q {
				if i+1 < len(s) && s[i+1] == q {
					b.WriteByte(q)
					i++
					continue
				}
				if b.Len() == 0 {
					return "", "", false
				}
				return b.String(), s[i+1:], true
			}
			b.WriteByte(s[i])
		}
		return "", "", false
	case '[':
		end := strings.IndexByte(s[1:], ']')
		if end <= 0 {
			return "", "", false
		}
		return s[1 : 1+end], s[2+end:], true
	default:
		i := 0
		for i < len(s) {
			c := s[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '$' {
				i++
				continue
			}
			break
		}
		if i == 0 {
			return "", "", false
		}
		return s[:i], s[i:], true
	}
}

func matchDBStmt(stmt, dbKind string) string {
	if rest, ok := consumeSQLKeyword(stmt, "USE"); ok {
		name, tail, ok := parseSQLIdent(rest)
		if !ok {
			return ""
		}
		tail = strings.TrimLeft(tail, " \t\r\n")
		if tail == "" || tail[0] == ';' {
			return name
		}
		return ""
	}
	rest, ok := consumeSQLKeyword(stmt, "CREATE")
	if !ok {
		return ""
	}
	if afterDB, ok := consumeSQLKeyword(rest, "DATABASE"); ok {
		rest = afterDB
	} else if normalizeDBKind(dbKind) == "mysql" {
		if afterSchema, ok := consumeSQLKeyword(rest, "SCHEMA"); ok {
			rest = afterSchema
		} else {
			return ""
		}
	} else {
		return ""
	}
	if r1, ok := consumeSQLKeyword(rest, "IF"); ok {
		if r2, ok := consumeSQLKeyword(r1, "NOT"); ok {
			if r3, ok := consumeSQLKeyword(r2, "EXISTS"); ok {
				rest = r3
			}
		}
	}
	name, tail, ok := parseSQLIdent(rest)
	if !ok {
		return ""
	}
	if tail == "" || tail[0] == ';' || tail[0] == ' ' || tail[0] == '\t' || tail[0] == '\r' || tail[0] == '\n' {
		return name
	}
	return ""
}

type sqlDialect struct {
	kind                string
	dashSpaceComment    bool // MySQL requires whitespace/control char or EOL after "--"
	hashComment         bool
	nestedBlockComments bool
	mysqlCondComment    bool
	backslashStrings    bool
	pgEscapeStrings     bool
	doubleQuoteString   bool
	backtickIdent       bool
	bracketIdent        bool
	dollarQuote         bool
}

func normalizeDBKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "postgresql", "postgres":
		return "postgresql"
	case "sqlite":
		return "sqlite"
	case "h2":
		return "h2"
	default:
		return "mysql"
	}
}

func dialectFor(kind string) sqlDialect {
	switch normalizeDBKind(kind) {
	case "postgresql":
		return sqlDialect{
			kind:                "postgresql",
			nestedBlockComments: true,
			pgEscapeStrings:     true,
			dollarQuote:         true,
		}
	case "sqlite":
		return sqlDialect{
			kind:          "sqlite",
			backtickIdent: true,
			bracketIdent:  true,
		}
	case "h2":
		return sqlDialect{
			kind:                "h2",
			nestedBlockComments: true,
			backtickIdent:       true,
			dollarQuote:         true,
		}
	default:
		return sqlDialect{
			kind:              "mysql",
			dashSpaceComment:  true,
			hashComment:       true,
			mysqlCondComment:  true,
			backslashStrings:  true,
			doubleQuoteString: true,
			backtickIdent:     true,
		}
	}
}

type sqlLexState int

const (
	sqlNormal sqlLexState = iota
	sqlBlockComment
	sqlSingleQuote
	sqlSingleQuoteEsc
	sqlDoubleQuoteStr
	sqlDoubleQuoteIdent
	sqlBacktickIdent
	sqlBracketIdent
	sqlDollarQuote
)

type sqlScanner struct {
	dialect      sqlDialect
	state        sqlLexState
	commentDepth int
	condDepth    int
	tag          string
}

func newSQLScanner(dbKind string) sqlScanner {
	return sqlScanner{dialect: dialectFor(dbKind)}
}

func isSQLIdentByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '$'
}

func isMySQLDashComment(s string, pos int) bool {
	if pos+2 == len(s) {
		return true
	}
	next := s[pos+2]
	return next <= ' ' || next == 0x7f
}

func matchDollarTag(s string) string {
	if len(s) < 2 || s[0] != '$' {
		return ""
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '$' {
			return s[:i+1]
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || (i > 1 && c >= '0' && c <= '9')) {
			return ""
		}
	}
	return ""
}

// scanLine advances dialect-aware SQL lexical state across one line, stripping comments
// and blanking string literal contents while preserving SQL tokens and quoted identifiers.
// If onSemi is non-nil, top-level semicolons invoke onSemi instead of being written to out.
func (s *sqlScanner) scanLine(line string, out *strings.Builder, onSemi func()) bool {
	topLevel := s.state == sqlNormal
	d := s.dialect
	for i := 0; i < len(line); {
		switch s.state {
		case sqlNormal:
			c := line[i]
			if c == '-' && i+1 < len(line) && line[i+1] == '-' {
				if !d.dashSpaceComment || isMySQLDashComment(line, i) {
					return topLevel
				}
			}
			if d.hashComment && c == '#' {
				return topLevel
			}
			if c == '/' && i+1 < len(line) && line[i+1] == '*' {
				if d.mysqlCondComment && i+2 < len(line) && line[i+2] == '!' {
					// MySQL executable conditional comment /*!50001 ... */ or /*!080400 ... */.
					i += 3
					for j := 0; j < 6 && i < len(line) && line[i] >= '0' && line[i] <= '9'; j++ {
						i++
					}
					s.condDepth++
					out.WriteByte(' ')
					continue
				}
				s.state = sqlBlockComment
				s.commentDepth = 1
				out.WriteByte(' ')
				i += 2
				continue
			}
			if d.mysqlCondComment && s.condDepth > 0 && c == '*' && i+1 < len(line) && line[i+1] == '/' {
				s.condDepth--
				out.WriteByte(' ')
				i += 2
				continue
			}
			if d.pgEscapeStrings && (c == 'E' || c == 'e') && i+1 < len(line) && line[i+1] == '\'' && (i == 0 || !isSQLIdentByte(line[i-1])) {
				s.state = sqlSingleQuoteEsc
				out.WriteString("''")
				i += 2
				continue
			}
			if c == '\'' {
				if d.backslashStrings {
					s.state = sqlSingleQuoteEsc
				} else {
					s.state = sqlSingleQuote
				}
				out.WriteString("''")
				i++
				continue
			}
			if c == '"' {
				if d.doubleQuoteString {
					s.state = sqlDoubleQuoteStr
					out.WriteString(`""`)
				} else {
					s.state = sqlDoubleQuoteIdent
					out.WriteByte('"')
				}
				i++
				continue
			}
			if d.backtickIdent && c == '`' {
				s.state = sqlBacktickIdent
				out.WriteByte('`')
				i++
				continue
			}
			if d.bracketIdent && c == '[' {
				s.state = sqlBracketIdent
				out.WriteByte('[')
				i++
				continue
			}
			if d.dollarQuote && c == '$' && (i == 0 || !isSQLIdentByte(line[i-1])) {
				if tag := matchDollarTag(line[i:]); tag != "" {
					s.state = sqlDollarQuote
					s.tag = tag
					out.WriteString("''")
					i += len(tag)
					continue
				}
			}
			if c == ';' && onSemi != nil {
				onSemi()
				i++
				continue
			}
			out.WriteByte(c)
			i++
		case sqlBlockComment:
			if d.nestedBlockComments && line[i] == '/' && i+1 < len(line) && line[i+1] == '*' {
				s.commentDepth++
				i += 2
				continue
			}
			if line[i] == '*' && i+1 < len(line) && line[i+1] == '/' {
				s.commentDepth--
				i += 2
				if s.commentDepth == 0 {
					s.state = sqlNormal
					out.WriteByte(' ')
				}
				continue
			}
			i++
		case sqlSingleQuote:
			if line[i] == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i += 2
					continue
				}
				s.state = sqlNormal
			}
			i++
		case sqlSingleQuoteEsc:
			if line[i] == '\\' && i+1 < len(line) {
				i += 2
				continue
			}
			if line[i] == '\'' {
				if i+1 < len(line) && line[i+1] == '\'' {
					i += 2
					continue
				}
				s.state = sqlNormal
			}
			i++
		case sqlDoubleQuoteStr:
			if line[i] == '\\' && i+1 < len(line) {
				i += 2
				continue
			}
			if line[i] == '"' {
				if i+1 < len(line) && line[i+1] == '"' {
					i += 2
					continue
				}
				s.state = sqlNormal
			}
			i++
		case sqlDoubleQuoteIdent:
			if line[i] == '"' {
				if i+1 < len(line) && line[i+1] == '"' {
					out.WriteString(`""`)
					i += 2
					continue
				}
				s.state = sqlNormal
			}
			out.WriteByte(line[i])
			i++
		case sqlBacktickIdent:
			if line[i] == '`' {
				if i+1 < len(line) && line[i+1] == '`' {
					out.WriteString("``")
					i += 2
					continue
				}
				s.state = sqlNormal
			}
			out.WriteByte(line[i])
			i++
		case sqlBracketIdent:
			if line[i] == ']' {
				s.state = sqlNormal
			}
			out.WriteByte(line[i])
			i++
		case sqlDollarQuote:
			if end := strings.Index(line[i:], s.tag); end >= 0 {
				s.state = sqlNormal
				i += end + len(s.tag)
				continue
			}
			return topLevel
		}
	}
	return topLevel
}

// sqlStatements splits SQL text into comment-stripped, string-blanked top-level statements
// according to the target database dialect.
func sqlStatements(text, dbKind string) []string {
	sc := newSQLScanner(dbKind)
	var stmts []string
	var cur strings.Builder
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			stmts = append(stmts, s)
		}
		cur.Reset()
	}
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		sc.scanLine(line, &cur, flush)
		cur.WriteByte('\n')
	}
	flush()
	return stmts
}

type mysqlTok struct {
	upper  string
	end    int
	quoted bool
}

// rewriteMySQLCreateDB inserts "IF NOT EXISTS" into top-level MySQL CREATE DATABASE / CREATE SCHEMA
// statements that omit it, handling tabs, newlines, comments, backticks, and multi-statement lines.
func rewriteMySQLCreateDB(text string) string {
	var insertions []int
	var toks []mysqlTok
	condDepth := 0
	finishStmt := func() {
		if len(toks) >= 3 &&
			!toks[0].quoted && toks[0].upper == "CREATE" &&
			!toks[1].quoted && (toks[1].upper == "DATABASE" || toks[1].upper == "SCHEMA") {
			hasIfNotExists := len(toks) >= 5 &&
				!toks[2].quoted && toks[2].upper == "IF" &&
				!toks[3].quoted && toks[3].upper == "NOT" &&
				!toks[4].quoted && toks[4].upper == "EXISTS"
			if !hasIfNotExists {
				insertions = append(insertions, toks[1].end)
			}
		}
		toks = toks[:0]
	}
	n := len(text)
	for i := 0; i < n; {
		c := text[i]
		// Whitespace
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			i++
			continue
		}
		// MySQL "-- " / "--\t" / "--\n" / "--<EOL>" comment
		if c == '-' && i+1 < n && text[i+1] == '-' && isMySQLDashComment(text, i) {
			i += 2
			for i < n && text[i] != '\n' {
				i++
			}
			continue
		}
		// MySQL "#" line comment
		if c == '#' {
			i++
			for i < n && text[i] != '\n' {
				i++
			}
			continue
		}
		// Block or MySQL conditional comment
		if c == '/' && i+1 < n && text[i+1] == '*' {
			if i+2 < n && text[i+2] == '!' {
				i += 3
				for j := 0; j < 6 && i < n && text[i] >= '0' && text[i] <= '9'; j++ {
					i++
				}
				condDepth++
				continue
			}
			i += 2
			if end := strings.Index(text[i:], "*/"); end >= 0 {
				i += end + 2
			} else {
				i = n
			}
			continue
		}
		if condDepth > 0 && c == '*' && i+1 < n && text[i+1] == '/' {
			condDepth--
			i += 2
			continue
		}
		// Single or double-quoted string literal
		if c == '\'' || c == '"' {
			q := c
			i++
			for i < n {
				if text[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if text[i] == q {
					if i+1 < n && text[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			if len(toks) < 6 {
				toks = append(toks, mysqlTok{quoted: true, end: i})
			}
			continue
		}
		// Backtick-quoted identifier
		if c == '`' {
			start := i
			i++
			for i < n {
				if text[i] == '`' {
					if i+1 < n && text[i+1] == '`' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			if len(toks) < 6 {
				toks = append(toks, mysqlTok{upper: strings.ToUpper(text[start:i]), quoted: true, end: i})
			}
			continue
		}
		if c == ';' {
			finishStmt()
			i++
			continue
		}
		// Unquoted word/identifier
		if isSQLIdentByte(c) {
			start := i
			i++
			for i < n && isSQLIdentByte(text[i]) {
				i++
			}
			if len(toks) < 6 {
				toks = append(toks, mysqlTok{upper: strings.ToUpper(text[start:i]), end: i})
			}
			continue
		}
		// Other punctuation / operator
		if len(toks) < 6 {
			toks = append(toks, mysqlTok{upper: text[i : i+1], end: i + 1})
		}
		i++
	}
	finishStmt()
	if len(insertions) == 0 {
		return text
	}
	var out strings.Builder
	out.Grow(len(text) + len(insertions)*len(" IF NOT EXISTS"))
	prev := 0
	for _, pos := range insertions {
		out.WriteString(text[prev:pos])
		if pos < len(text) && text[pos] != ' ' && text[pos] != '\t' && text[pos] != '\r' && text[pos] != '\n' {
			out.WriteString(" IF NOT EXISTS ")
		} else {
			out.WriteString(" IF NOT EXISTS")
		}
		prev = pos
	}
	out.WriteString(text[prev:])
	return out.String()
}

type SQLFile struct{ Name, Text string }

// ReadSQL resolves explicit external SQL files using the default MySQL dialect.
func ReadSQL(root string, files []string) ([]SQLFile, error) {
	return ReadSQLKind(root, "", files)
}

// ReadSQLKind resolves explicit external SQL files using dialect-aware scanning,
// with any nested SOURCE directives confined to the entry's directory.
func ReadSQLKind(root, dbKind string, files []string) ([]SQLFile, error) {
	kind := normalizeDBKind(dbKind)
	var out []SQLFile
	seen := map[string]bool{}
	total := 0
	for _, file := range files {
		if !filepath.IsAbs(file) && !local(file) {
			return nil, fmt.Errorf("脚本请使用项目内相对路径或完整绝对路径")
		}
		base := filepath.Dir(file)
		if !filepath.IsAbs(base) {
			base = filepath.Join(root, base)
		}
		base, err := filepath.EvalSymlinks(base)
		if err != nil {
			return nil, fmt.Errorf("找不到 SQL 目录")
		}
		if !filepath.IsAbs(file) {
			r, e := filepath.EvalSymlinks(root)
			if e != nil {
				return nil, e
			}
			rel, e := filepath.Rel(r, base)
			if e != nil || !filepath.IsLocal(rel) {
				return nil, fmt.Errorf("脚本目录不能越界")
			}
		}
		r, e := os.OpenRoot(base)
		if e != nil {
			return nil, e
		}
		var visit func(string, int) error
		visit = func(n string, depth int) error {
			full := filepath.Join(base, n)
			if depth > 24 || len(seen) >= 256 || seen[full] || !local(n) || !strings.EqualFold(path.Ext(n), ".sql") {
				return fmt.Errorf("脚本存在重复、循环、越界或格式错误，位置 %s", n)
			}
			seen[full] = true
			st, e := r.Lstat(n)
			if e != nil || !st.Mode().IsRegular() || st.Size() > 128<<20 {
				return fmt.Errorf("脚本缺失、为链接或超过 128 MiB，位置 %s", n)
			}
			total += int(st.Size())
			if total > 256<<20 {
				return fmt.Errorf("SQL 总量超过 256 MiB")
			}
			b, e := r.ReadFile(n)
			if e != nil || !utf8.Valid(b) {
				return fmt.Errorf("脚本需为 UTF-8 文本，位置 %s", n)
			}
			var chunk strings.Builder
			flush := func() {
				if chunk.Len() > 0 {
					text := chunk.String()
					if kind == "mysql" {
						// The launcher has already created the selected schema before this script runs.
						text = rewriteMySQLCreateDB(text)
					}
					out = append(out, SQLFile{path.Base(n), text})
					chunk.Reset()
				}
			}
			sc := newSQLScanner(kind)
			for _, line := range strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n") {
				var codeBuf strings.Builder
				topLevel := sc.scanLine(line, &codeBuf, nil)
				codeTrim := strings.TrimSpace(codeBuf.String())
				trim := strings.TrimSpace(line)
				candidate := trim
				if !topLevel {
					candidate = codeTrim
				} else if !source.MatchString(candidate) && !sourcePrefix.MatchString(candidate) && !strings.HasPrefix(candidate, "\\") {
					candidate = codeTrim
				}
				if candidate != "" {
					if m := source.FindStringSubmatch(candidate); m != nil {
						if !topLevel || sc.state != sqlNormal {
							return fmt.Errorf("请将 SOURCE 指令单独写在注释之外的新行，位置 %s", n)
						}
						if numberedMigration.MatchString(path.Base(n)) {
							return fmt.Errorf("编号迁移脚本 %s 不支持 SOURCE，请把每段 SQL 放在独立的递增版本文件中", n)
						}
						flush()
						if !local(m[1]) {
							return fmt.Errorf("SOURCE 路径不能越界")
						}
						if e = visit(path.Join(path.Dir(n), m[1]), depth+1); e != nil {
							return e
						}
						continue
					}
					if sourcePrefix.MatchString(candidate) || strings.HasPrefix(candidate, "\\") {
						return fmt.Errorf("不支持的客户端命令，位置 %s", n)
					}
				}
				chunk.WriteString(line + "\n")
			}
			flush()
			return nil
		}
		err = visit(filepath.Base(file), 0)
		r.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
func SQLInputs(r *os.Root, a Plan, o Choices) []string {
	var files []string
	if o.SQL != "" {
		for _, line := range strings.Split(o.SQL, "\n") {
			if f := strings.TrimSpace(line); f != "" {
				files = append(files, f)
			}
		}
		return files
	}
	for _, dir := range []string{path.Join(a.Backend, "sql"), "sql", path.Join(a.Backend, a.Module, "src/main/resources"), "."} {
		if has(r, path.Join(dir, "init.sql")) {
			return []string{path.Join(dir, "init.sql")}
		}
		for _, file := range []string{"schema.sql", "data.sql"} {
			if has(r, path.Join(dir, file)) {
				files = append(files, path.Join(dir, file))
			}
		}
		if len(files) > 0 {
			return files
		}
	}
	return nil
}
func (p *Project) findSQL(root string, r *os.Root, o Choices, hints string) {
	original := hints
	hints = strings.ToLower(hints)
	if o.DB == "" && !strings.Contains(hints, "jdbc:mysql:") && strings.Contains(hints, "db-kind=postgresql") {
		o.DB = "postgresql"
	}
	for _, kind := range []string{"h2", "sqlite", "postgresql"} {
		if strings.Contains(hints, "jdbc:"+kind+":") {
			if o.DB != "" && o.DB != kind {
				p.fail("DATABASE", ".", "数据库选项与检测到的 JDBC 类型不一致")
				return
			}
			o.DB = kind
		}
	}
	if o.DB == "h2" || o.DB == "sqlite" || o.DB == "postgresql" {
		if p.Adapt.C2C || strings.Contains(hints, "jdbc:mysql:") {
			p.fail("DATABASE", ".", "不能自动转换 MySQL 数据库类型")
			return
		}
		p.DBKind = o.DB
		if o.DB == "h2" && p.JVM() < 17 {
			if o.JVM != "" {
				p.fail("JDK", ".", "H2 需要 Java 17、21 或 25")
			} else {
				p.Adapt.Runtime = 17
			}
		}
	}
	if o.DB == "none" {
		if o.SQL != "" || o.Database != "" {
			p.fail("DATABASE", ".", "不使用数据库时请清空库名和脚本")
		}
		if strings.Contains(hints, "jdbc:mysql:") {
			p.fail("DATABASE", ".", "检测到 MySQL 连接，请启用独立 MySQL 或移除源码中的外部连接")
		}
		return
	}
	files := SQLInputs(r, *p.Adapt, o)
	db := o.Database
	if db == "" {
		if m := jdbcDB.FindStringSubmatch(original); m != nil {
			db = m[1]
		}
	}
	scripts, e := ReadSQLKind(root, p.DBKind, files)
	if e != nil {
		p.fail("SQL_IMPORT", ".", e.Error())
		return
	}
	for _, v := range scripts {
		p.Scripts = append(p.Scripts, v.Name)
		destructive := false
		for _, stmt := range sqlStatements(v.Text, p.DBKind) {
			if sourcePrefix.MatchString(stmt) || strings.HasPrefix(stmt, "\\") {
				p.fail("SQL_IMPORT", v.Name, "不支持的客户端命令或同行 SOURCE，请将 SOURCE 单独成行")
				return
			}
			if isDestructiveSQL(stmt) {
				destructive = true
			}
			if target := matchDBStmt(stmt, p.DBKind); target != "" {
				if p.UsesJDBC() {
					p.fail("SQL_DB", v.Name, "当前数据库由工作台创建，请移除 USE 或 CREATE DATABASE")
					return
				}
				if db != "" && db != target {
					p.fail("SQL_DB", v.Name, "脚本指定的数据库与当前库名不一致，请统一后再导入")
					return
				}
				db = target
			}
		}
		if destructive {
			p.Destructive = append(p.Destructive, v.Name)
		}
	}
	if len(files) > 0 && len(scripts) == 0 {
		p.fail("SQL_IMPORT", ".", "没有可导入的 SQL 脚本")
	}
	if db == "" && (len(files) > 0 || p.UsesJDBC() || o.DB == "mysql" || strings.Contains(hints, "jdbc:mysql:")) {
		db = "appdb"
	}
	if db != "" && !ValidDatabase(db) {
		p.fail("DATABASE", ".", "库名需以字母开头，可用数字、下划线和横线，不得使用系统库")
	}
	if p.PostgreSQL() && (len(db) > 63 || slices.Contains([]string{"postgres", "template0", "template1"}, strings.ToLower(db))) {
		p.fail("DATABASE", ".", "PostgreSQL 库名最长 63 个字符，不能使用系统库")
	}
	p.Database = db
	if len(p.Destructive) > 0 {
		p.warn("SQL_RESET", strings.Join(slices.Compact(p.Destructive), "、"), "含删表或清空数据操作。只在首次创建的独立库中按顺序导入。")
	}
	if db != "" && len(scripts) == 0 {
		p.warn("EMPTY_DB", db, "将创建空库。需要表结构时请指定 SQL 脚本。")
	}
}
