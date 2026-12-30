package detect

import (
	"math/big"
	"strings"
)

type sqlTokKind int

const (
	tokWord sqlTokKind = iota
	tokNumber
	tokString
	tokIdent
	tokOp
	tokLParen
	tokRParen
)

type sqlTok struct {
	kind   sqlTokKind
	upper  string
	quoted bool
	depth  int
}

func tokenizeSQLStmt(stmt string) []sqlTok {
	var toks []sqlTok
	depth := 0
	n := len(stmt)
	for i := 0; i < n; {
		c := stmt[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if c == '(' {
			toks = append(toks, sqlTok{kind: tokLParen, upper: "(", depth: depth})
			depth++
			i++
			continue
		}
		if c == ')' {
			if depth > 0 {
				depth--
			}
			toks = append(toks, sqlTok{kind: tokRParen, upper: ")", depth: depth})
			i++
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			q := c
			i++
			for i < n {
				if stmt[i] == q {
					if i+1 < n && stmt[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			k := tokIdent
			if q == '\'' {
				k = tokString
			}
			toks = append(toks, sqlTok{kind: k, quoted: true, depth: depth})
			continue
		}
		if c == '[' {
			i++
			for i < n && stmt[i] != ']' {
				i++
			}
			if i < n {
				i++
			}
			toks = append(toks, sqlTok{kind: tokIdent, quoted: true, depth: depth})
			continue
		}
		// Numeric literal (digits with optional decimal fraction, or leading dot like .5).
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && stmt[i+1] >= '0' && stmt[i+1] <= '9') {
			start := i
			hasDot := c == '.'
			i++
			for i < n {
				if stmt[i] >= '0' && stmt[i] <= '9' {
					i++
					continue
				}
				if !hasDot && stmt[i] == '.' && i+1 < n && stmt[i+1] >= '0' && stmt[i+1] <= '9' {
					hasDot = true
					i++
					continue
				}
				break
			}
			toks = append(toks, sqlTok{kind: tokNumber, upper: stmt[start:i], depth: depth})
			continue
		}
		if isSQLIdentByte(c) {
			start := i
			i++
			for i < n && isSQLIdentByte(stmt[i]) {
				i++
			}
			toks = append(toks, sqlTok{kind: tokWord, upper: strings.ToUpper(stmt[start:i]), depth: depth})
			continue
		}
		// Multi-character SQL operators.
		if i+2 < n {
			tri := stmt[i : i+3]
			if tri == "<=>" || tri == "->>" {
				toks = append(toks, sqlTok{kind: tokOp, upper: tri, depth: depth})
				i += 3
				continue
			}
		}
		if i+1 < n {
			pair := stmt[i : i+2]
			switch pair {
			case "<>", "!=", "<=", ">=", "::", "||", "&&", "->", "=>":
				toks = append(toks, sqlTok{kind: tokOp, upper: pair, depth: depth})
				i += 2
				continue
			}
		}
		toks = append(toks, sqlTok{kind: tokOp, upper: stmt[i : i+1], depth: depth})
		i++
	}
	return toks
}

// parenGroupRange returns the inner slice bounds [innerStart, innerEnd), the token
// index right after the matching ')', and whether the '(' at start was properly closed.
// For unclosed parentheses, closed is false and next is len(toks).
func parenGroupRange(toks []sqlTok, start int) (innerStart, innerEnd, next int, closed bool) {
	if start < 0 || start >= len(toks) || toks[start].quoted || toks[start].upper != "(" {
		return 0, 0, start, false
	}
	base := toks[start].depth
	for i := start + 1; i < len(toks); i++ {
		if !toks[i].quoted && toks[i].upper == ")" && toks[i].depth == base {
			return start + 1, i, i + 1, true
		}
	}
	return 0, 0, len(toks), false
}

type triVal uint8

const (
	triUnknown triVal = iota
	triFalse
	triTrue
)

func triNot(a triVal) triVal {
	switch a {
	case triTrue:
		return triFalse
	case triFalse:
		return triTrue
	default:
		return triUnknown
	}
}

func triAnd(a, b triVal) triVal {
	if a == triFalse || b == triFalse {
		return triFalse
	}
	if a == triTrue && b == triTrue {
		return triTrue
	}
	return triUnknown
}

func triOr(a, b triVal) triVal {
	if a == triTrue || b == triTrue {
		return triTrue
	}
	if a == triFalse && b == triFalse {
		return triFalse
	}
	return triUnknown
}

type constKind uint8

const (
	valUnknown constKind = iota
	valNull
	valBool
	valNum
)

const (
	maxSQLNumDigits = 128
	maxSQLRatBits   = 512
)

type sqlConst struct {
	kind  constKind
	b     bool
	rat   *big.Rat
	isInt bool
}

func numConst(r *big.Rat, isInt bool) sqlConst {
	if r == nil || r.Num().BitLen() > maxSQLRatBits || r.Denom().BitLen() > maxSQLRatBits {
		return sqlConst{kind: valUnknown}
	}
	return sqlConst{kind: valNum, rat: r, isInt: isInt}
}

// isTerminatingDecimal reports whether r has an exact finite decimal representation
// (i.e. reduced denominator only has prime factors 2 and 5). Non-terminating divisions
// like 1.0/3.0 differ in rounding precision across SQL engines, so we treat them as unknown.
func isTerminatingDecimal(r *big.Rat) bool {
	if r == nil {
		return false
	}
	d := new(big.Int).Set(r.Denom())
	zero := big.NewInt(0)
	two := big.NewInt(2)
	five := big.NewInt(5)
	rem := new(big.Int)
	for {
		q, m := new(big.Int).QuoRem(d, two, rem)
		if m.Cmp(zero) != 0 {
			break
		}
		d = q
	}
	for {
		q, m := new(big.Int).QuoRem(d, five, rem)
		if m.Cmp(zero) != 0 {
			break
		}
		d = q
	}
	return d.Cmp(big.NewInt(1)) == 0
}

func (c sqlConst) asBool() triVal {
	switch c.kind {
	case valBool:
		if c.b {
			return triTrue
		}
		return triFalse
	case valNum:
		if c.rat != nil && c.rat.Sign() != 0 {
			return triTrue
		}
		return triFalse
	default:
		return triUnknown
	}
}

func compareConst(lhs sqlConst, op string, rhs sqlConst) triVal {
	if op == "<=>" {
		if lhs.kind == valNull && rhs.kind == valNull {
			return triTrue
		}
		if lhs.kind == valNull || rhs.kind == valNull {
			if lhs.kind == valUnknown || rhs.kind == valUnknown {
				return triUnknown
			}
			return triFalse
		}
		op = "="
	}
	if lhs.kind == valNull || rhs.kind == valNull || lhs.kind == valUnknown || rhs.kind == valUnknown {
		return triUnknown
	}
	if lhs.kind == valBool && rhs.kind == valBool {
		switch op {
		case "=":
			if lhs.b == rhs.b {
				return triTrue
			}
			return triFalse
		case "!=", "<>":
			if lhs.b != rhs.b {
				return triTrue
			}
			return triFalse
		default:
			return triUnknown
		}
	}
	if lhs.kind == valNum && rhs.kind == valNum && lhs.rat != nil && rhs.rat != nil {
		cmp := lhs.rat.Cmp(rhs.rat)
		var ok bool
		switch op {
		case "=":
			ok = cmp == 0
		case "!=", "<>":
			ok = cmp != 0
		case "<":
			ok = cmp < 0
		case "<=":
			ok = cmp <= 0
		case ">":
			ok = cmp > 0
		case ">=":
			ok = cmp >= 0
		default:
			return triUnknown
		}
		if ok {
			return triTrue
		}
		return triFalse
	}
	return triUnknown
}

const maxSQLExprDepth = 64

type sqlExprParser struct {
	toks     []sqlTok
	pos      int
	recDepth int
	dbKind   string
}

func isAlwaysTruePredicate(pred []sqlTok, dbKind string) bool {
	if len(pred) == 0 {
		return false
	}
	p := &sqlExprParser{toks: pred, dbKind: normalizeDBKind(dbKind)}
	res := p.parseOr()
	if p.pos < len(p.toks) {
		// Unparsed trailing tokens in the WHERE predicate -> refuse to assert tautology.
		return false
	}
	return res == triTrue
}

func (p *sqlExprParser) integerDivision() bool {
	// PostgreSQL, SQLite, and H2 use truncating integer division for int / int;
	// MySQL uses decimal division for '/' and keyword DIV for integer division.
	return p.dbKind != "mysql"
}

func (p *sqlExprParser) eof() bool {
	return p.pos >= len(p.toks)
}

func (p *sqlExprParser) peek() sqlTok {
	return p.toks[p.pos]
}

func (p *sqlExprParser) isWord(w string) bool {
	return !p.eof() && p.toks[p.pos].kind == tokWord && p.toks[p.pos].upper == w
}

func (p *sqlExprParser) matchWord(w string) bool {
	if p.isWord(w) {
		p.pos++
		return true
	}
	return false
}

func (p *sqlExprParser) isOp(op string) bool {
	return !p.eof() && p.toks[p.pos].kind == tokOp && p.toks[p.pos].upper == op
}

func (p *sqlExprParser) atBoolBoundary() bool {
	if p.eof() {
		return true
	}
	t := p.toks[p.pos]
	if t.kind == tokRParen {
		return true
	}
	if t.kind == tokWord && (t.upper == "OR" || t.upper == "AND") {
		return true
	}
	if t.kind == tokOp && (t.upper == "," || t.upper == ";") {
		return true
	}
	return false
}

func (p *sqlExprParser) skipToBoolBoundary() {
	for !p.eof() {
		t := p.toks[p.pos]
		if t.kind == tokLParen {
			_, _, next, _ := parenGroupRange(p.toks, p.pos)
			if next <= p.pos {
				p.pos++
			} else {
				p.pos = next
			}
			continue
		}
		if t.kind == tokWord && t.upper == "CASE" {
			p.skipCaseExpr()
			continue
		}
		if p.atBoolBoundary() {
			return
		}
		p.pos++
	}
}

func (p *sqlExprParser) skipCaseExpr() {
	depth := 0
	for !p.eof() {
		t := p.toks[p.pos]
		if t.kind == tokLParen {
			_, _, next, _ := parenGroupRange(p.toks, p.pos)
			if next <= p.pos {
				p.pos++
			} else {
				p.pos = next
			}
			continue
		}
		p.pos++
		if t.kind == tokWord {
			if t.upper == "CASE" {
				depth++
			} else if t.upper == "END" {
				depth--
				if depth <= 0 {
					return
				}
			}
		}
	}
}

func (p *sqlExprParser) parseOr() triVal {
	if p.recDepth >= maxSQLExprDepth {
		p.skipToBoolBoundary()
		return triUnknown
	}
	p.recDepth++
	defer func() { p.recDepth-- }()

	lhs := p.parseAnd()
	for p.matchWord("OR") {
		rhs := p.parseAnd()
		lhs = triOr(lhs, rhs)
	}
	return lhs
}

func (p *sqlExprParser) parseAnd() triVal {
	if p.recDepth >= maxSQLExprDepth {
		p.skipToBoolBoundary()
		return triUnknown
	}
	p.recDepth++
	defer func() { p.recDepth-- }()

	lhs := p.parseNot()
	for p.matchWord("AND") {
		rhs := p.parseNot()
		lhs = triAnd(lhs, rhs)
	}
	return lhs
}

func (p *sqlExprParser) parseNot() triVal {
	if p.recDepth >= maxSQLExprDepth {
		p.skipToBoolBoundary()
		return triUnknown
	}
	if p.matchWord("NOT") {
		p.recDepth++
		res := triNot(p.parseNot())
		p.recDepth--
		return res
	}
	return p.parsePredicate()
}

func (p *sqlExprParser) parsePredicate() triVal {
	if p.eof() {
		return triUnknown
	}
	// EXISTS (...) -> unknown predicate.
	if p.matchWord("EXISTS") {
		if !p.eof() && p.peek().kind == tokLParen {
			_, _, next, _ := parenGroupRange(p.toks, p.pos)
			p.pos = next
		}
		if !p.atBoolBoundary() {
			p.skipToBoolBoundary()
		}
		return triUnknown
	}

	// Disambiguate parenthesized boolean expression "(1=1 OR id=3)" vs value expression "(1+1) = 2".
	if p.peek().kind == tokLParen {
		innerStart, innerEnd, end, closed := parenGroupRange(p.toks, p.pos)
		if !closed {
			p.pos = len(p.toks)
			return triUnknown
		}
		afterIsBoolBoundary := end >= len(p.toks) ||
			p.toks[end].kind == tokRParen ||
			(p.toks[end].kind == tokWord && (p.toks[end].upper == "OR" || p.toks[end].upper == "AND" || p.toks[end].upper == "IS")) ||
			(p.toks[end].kind == tokOp && (p.toks[end].upper == "," || p.toks[end].upper == ";"))
		if afterIsBoolBoundary {
			inner := p.toks[innerStart:innerEnd]
			sub := &sqlExprParser{toks: inner, recDepth: p.recDepth + 1, dbKind: p.dbKind}
			res := sub.parseOr()
			if sub.pos < len(inner) {
				res = triUnknown
			}
			p.pos = end
			if p.isWord("IS") {
				res = p.parseIsSuffix(triToConst(res))
			}
			if !p.atBoolBoundary() {
				p.skipToBoolBoundary()
				return triUnknown
			}
			return res
		}
	}

	lhs := p.parseVal()

	// IS [NOT] TRUE / FALSE / UNKNOWN / NULL / DISTINCT FROM rhs
	if p.isWord("IS") {
		res := p.parseIsSuffix(lhs)
		if !p.atBoolBoundary() {
			p.skipToBoolBoundary()
			return triUnknown
		}
		return res
	}

	// Comparison operators: =, !=, <>, <, <=, >, >=, <=>
	if !p.eof() && p.peek().kind == tokOp {
		op := p.peek().upper
		switch op {
		case "=", "!=", "<>", "<", "<=", ">", ">=", "<=>":
			p.pos++
			if p.matchWord("ANY") || p.matchWord("ALL") || p.matchWord("SOME") {
				if !p.eof() && p.peek().kind == tokLParen {
					_, _, next, _ := parenGroupRange(p.toks, p.pos)
					p.pos = next
				}
				if !p.atBoolBoundary() {
					p.skipToBoolBoundary()
				}
				return triUnknown
			}
			rhs := p.parseVal()
			res := compareConst(lhs, op, rhs)
			if !p.atBoolBoundary() {
				p.skipToBoolBoundary()
				return triUnknown
			}
			return res
		}
	}

	// [NOT] (BETWEEN ... AND ... | IN (...) | LIKE/ILIKE/REGEXP/RLIKE/GLOB/MATCH | SIMILAR TO)
	negated := false
	saved := p.pos
	if p.matchWord("NOT") {
		negated = true
	}
	if p.matchWord("BETWEEN") {
		lo := p.parseVal()
		if p.matchWord("AND") {
			hi := p.parseVal()
			res := triUnknown
			if lhs.kind == valNum && lo.kind == valNum && hi.kind == valNum && lhs.rat != nil && lo.rat != nil && hi.rat != nil {
				if lhs.rat.Cmp(lo.rat) >= 0 && lhs.rat.Cmp(hi.rat) <= 0 {
					res = triTrue
				} else {
					res = triFalse
				}
				if negated {
					res = triNot(res)
				}
			}
			if !p.atBoolBoundary() {
				p.skipToBoolBoundary()
				return triUnknown
			}
			return res
		}
		p.skipToBoolBoundary()
		return triUnknown
	}
	if p.matchWord("IN") {
		res := p.parseInList(lhs, negated)
		if !p.atBoolBoundary() {
			p.skipToBoolBoundary()
			return triUnknown
		}
		return res
	}
	if p.matchWord("LIKE") || p.matchWord("ILIKE") || p.matchWord("REGEXP") || p.matchWord("RLIKE") || p.matchWord("GLOB") || p.matchWord("MATCH") {
		_ = p.parseVal()
		if p.matchWord("ESCAPE") {
			_ = p.parseVal()
		}
		if !p.atBoolBoundary() {
			p.skipToBoolBoundary()
		}
		return triUnknown
	}
	if p.matchWord("SIMILAR") && p.matchWord("TO") {
		_ = p.parseVal()
		if p.matchWord("ESCAPE") {
			_ = p.parseVal()
		}
		if !p.atBoolBoundary() {
			p.skipToBoolBoundary()
		}
		return triUnknown
	}
	if negated {
		p.pos = saved
	}

	if !p.atBoolBoundary() {
		p.skipToBoolBoundary()
		return triUnknown
	}
	return lhs.asBool()
}

func triToConst(t triVal) sqlConst {
	switch t {
	case triTrue:
		return sqlConst{kind: valBool, b: true}
	case triFalse:
		return sqlConst{kind: valBool, b: false}
	default:
		return sqlConst{kind: valUnknown}
	}
}

func (p *sqlExprParser) parseIsSuffix(lhs sqlConst) triVal {
	if !p.matchWord("IS") {
		return triUnknown
	}
	neg := p.matchWord("NOT")
	var res triVal
	switch {
	case p.matchWord("TRUE"):
		switch lhs.kind {
		case valBool:
			if lhs.b {
				res = triTrue
			} else {
				res = triFalse
			}
		case valNull:
			res = triFalse
		default:
			res = triUnknown
		}
	case p.matchWord("FALSE"):
		switch lhs.kind {
		case valBool:
			if !lhs.b {
				res = triTrue
			} else {
				res = triFalse
			}
		case valNull:
			res = triFalse
		default:
			res = triUnknown
		}
	case p.matchWord("NULL"):
		switch lhs.kind {
		case valNull:
			res = triTrue
		case valBool, valNum:
			res = triFalse
		default:
			res = triUnknown
		}
	case p.matchWord("UNKNOWN"):
		switch lhs.kind {
		case valNull:
			res = triTrue
		case valBool:
			res = triFalse
		default:
			res = triUnknown
		}
	case p.matchWord("DISTINCT") && p.matchWord("FROM"):
		rhs := p.parseVal()
		eq := compareConst(lhs, "<=>", rhs)
		res = triNot(eq)
	default:
		return triUnknown
	}
	if neg {
		res = triNot(res)
	}
	return res
}

func (p *sqlExprParser) parseInList(lhs sqlConst, negated bool) triVal {
	if p.eof() || p.peek().kind != tokLParen {
		return triUnknown
	}
	innerStart, innerEnd, end, closed := parenGroupRange(p.toks, p.pos)
	p.pos = end
	if !closed {
		return triUnknown
	}
	inner := p.toks[innerStart:innerEnd]
	if lhs.kind != valNum && lhs.kind != valBool {
		return triUnknown
	}
	if len(inner) == 0 {
		return triUnknown
	}
	// Subquery inside IN (SELECT ...) -> unknown.
	if inner[0].kind == tokWord && (inner[0].upper == "SELECT" || inner[0].upper == "WITH") {
		return triUnknown
	}
	sub := &sqlExprParser{toks: inner, recDepth: p.recDepth + 1, dbKind: p.dbKind}
	matched := false
	hasUnknown := false
	for !sub.eof() {
		item := sub.parseVal()
		cmp := compareConst(lhs, "=", item)
		if cmp == triTrue {
			matched = true
		} else if cmp == triUnknown {
			hasUnknown = true
		}
		if sub.eof() {
			break
		}
		if !sub.isOp(",") {
			return triUnknown
		}
		sub.pos++
	}
	var res triVal
	if matched {
		res = triTrue
	} else if hasUnknown {
		res = triUnknown
	} else {
		res = triFalse
	}
	if negated {
		res = triNot(res)
	}
	return res
}

func (p *sqlExprParser) parseVal() sqlConst {
	if p.recDepth >= maxSQLExprDepth {
		return sqlConst{kind: valUnknown}
	}
	p.recDepth++
	defer func() { p.recDepth-- }()
	return p.parseAdd()
}

func (p *sqlExprParser) parseAdd() sqlConst {
	lhs := p.parseMul()
	for !p.eof() && p.peek().kind == tokOp {
		op := p.peek().upper
		if op != "+" && op != "-" && op != "||" {
			break
		}
		p.pos++
		rhs := p.parseMul()
		if op == "||" {
			lhs = sqlConst{kind: valUnknown}
			continue
		}
		if lhs.kind == valNum && rhs.kind == valNum && lhs.rat != nil && rhs.rat != nil {
			res := new(big.Rat)
			if op == "+" {
				res.Add(lhs.rat, rhs.rat)
			} else {
				res.Sub(lhs.rat, rhs.rat)
			}
			lhs = numConst(res, lhs.isInt && rhs.isInt)
			continue
		}
		lhs = sqlConst{kind: valUnknown}
	}
	return lhs
}

func (p *sqlExprParser) parseMul() sqlConst {
	lhs := p.parseUnary()
	for !p.eof() {
		op := ""
		if p.peek().kind == tokOp {
			switch p.peek().upper {
			case "*", "/", "%":
				op = p.peek().upper
			}
		} else if p.dbKind == "mysql" && p.peek().kind == tokWord && p.peek().upper == "DIV" {
			op = "DIV"
		}
		if op == "" {
			break
		}
		p.pos++
		rhs := p.parseUnary()
		if lhs.kind != valNum || rhs.kind != valNum || lhs.rat == nil || rhs.rat == nil {
			lhs = sqlConst{kind: valUnknown}
			continue
		}
		switch op {
		case "*":
			res := new(big.Rat).Mul(lhs.rat, rhs.rat)
			lhs = numConst(res, lhs.isInt && rhs.isInt)
		case "DIV":
			// MySQL integer division (truncating toward zero) when operands are integers.
			if rhs.rat.Sign() == 0 || !lhs.isInt || !rhs.isInt || !lhs.rat.IsInt() || !rhs.rat.IsInt() {
				lhs = sqlConst{kind: valUnknown}
			} else {
				q := new(big.Int).Quo(lhs.rat.Num(), rhs.rat.Num())
				lhs = numConst(new(big.Rat).SetInt(q), true)
			}
		case "/":
			if rhs.rat.Sign() == 0 {
				lhs = sqlConst{kind: valUnknown}
				continue
			}
			if lhs.isInt && rhs.isInt && lhs.rat.IsInt() && rhs.rat.IsInt() && p.integerDivision() {
				// PostgreSQL / SQLite / H2: integer / integer truncates toward zero.
				q := new(big.Int).Quo(lhs.rat.Num(), rhs.rat.Num())
				lhs = numConst(new(big.Rat).SetInt(q), true)
			} else {
				res := new(big.Rat).Quo(lhs.rat, rhs.rat)
				if !isTerminatingDecimal(res) {
					// Avoid precision disagreements across SQL engines on repeating decimals (e.g. 1.0/3.0).
					lhs = sqlConst{kind: valUnknown}
				} else {
					lhs = numConst(res, false)
				}
			}
		case "%":
			if rhs.rat.Sign() == 0 || !lhs.isInt || !rhs.isInt || !lhs.rat.IsInt() || !rhs.rat.IsInt() {
				lhs = sqlConst{kind: valUnknown}
			} else {
				r := new(big.Int).Rem(lhs.rat.Num(), rhs.rat.Num())
				lhs = numConst(new(big.Rat).SetInt(r), true)
			}
		}
	}
	return lhs
}

func (p *sqlExprParser) parseUnary() sqlConst {
	if !p.eof() && p.peek().kind == tokOp && (p.peek().upper == "+" || p.peek().upper == "-") {
		neg := p.peek().upper == "-"
		p.pos++
		v := p.parseUnary()
		if v.kind == valNum && v.rat != nil {
			res := new(big.Rat).Set(v.rat)
			if neg {
				res.Neg(res)
			}
			return numConst(res, v.isInt)
		}
		return sqlConst{kind: valUnknown}
	}
	return p.parsePostfix()
}

func (p *sqlExprParser) parsePostfix() sqlConst {
	v := p.parseAtom()
	for !p.eof() {
		// PostgreSQL type cast: expr::type
		if p.isOp("::") {
			p.pos++
			if !p.eof() && (p.peek().kind == tokWord || p.peek().kind == tokIdent) {
				typeName := p.peek().upper
				p.pos++
				if p.isWord("PRECISION") || p.isWord("VARYING") {
					p.pos++
				}
				if !p.eof() && p.peek().kind == tokLParen {
					_, _, next, _ := parenGroupRange(p.toks, p.pos)
					p.pos = next
				}
				switch typeName {
				case "INT", "INT2", "INT4", "INT8", "INTEGER", "BIGINT", "SMALLINT":
					if v.kind == valNum && v.rat != nil && v.rat.IsInt() {
						v.isInt = true
					} else {
						v = sqlConst{kind: valUnknown}
					}
				case "NUMERIC", "DECIMAL", "FLOAT", "FLOAT4", "FLOAT8", "REAL", "DOUBLE":
					if v.kind == valNum && v.rat != nil {
						v.isInt = false
					} else {
						v = sqlConst{kind: valUnknown}
					}
				case "BOOL", "BOOLEAN":
					if v.kind != valBool {
						v = sqlConst{kind: valUnknown}
					}
				default:
					v = sqlConst{kind: valUnknown}
				}
			} else {
				v = sqlConst{kind: valUnknown}
			}
			continue
		}
		// JSON/member access operators: a.b, a->'k', a->>'k'
		if p.isOp(".") || p.isOp("->") || p.isOp("->>") {
			p.pos++
			if !p.eof() {
				p.pos++
			}
			v = sqlConst{kind: valUnknown}
			continue
		}
		break
	}
	return v
}

func (p *sqlExprParser) parseAtom() sqlConst {
	if p.eof() {
		return sqlConst{kind: valUnknown}
	}
	t := p.peek()
	switch t.kind {
	case tokLParen:
		innerStart, innerEnd, end, closed := parenGroupRange(p.toks, p.pos)
		p.pos = end
		if !closed {
			return sqlConst{kind: valUnknown}
		}
		inner := p.toks[innerStart:innerEnd]
		if len(inner) == 0 {
			return sqlConst{kind: valUnknown}
		}
		sub := &sqlExprParser{toks: inner, recDepth: p.recDepth + 1, dbKind: p.dbKind}
		v := sub.parseVal()
		if sub.pos == len(inner) {
			return v
		}
		// Parenthesized boolean expression used as a value, e.g. "(1=1) = TRUE".
		sub2 := &sqlExprParser{toks: inner, recDepth: p.recDepth + 1, dbKind: p.dbKind}
		bv := sub2.parseOr()
		if sub2.pos == len(inner) {
			return triToConst(bv)
		}
		return sqlConst{kind: valUnknown}
	case tokNumber:
		p.pos++
		if len(t.upper) > maxSQLNumDigits {
			return sqlConst{kind: valUnknown}
		}
		r, ok := new(big.Rat).SetString(t.upper)
		if !ok {
			return sqlConst{kind: valUnknown}
		}
		return numConst(r, !strings.Contains(t.upper, "."))
	case tokString:
		// String literals are blanked to '' during lexical scanning so contents are unknown.
		p.pos++
		return sqlConst{kind: valUnknown}
	case tokIdent:
		p.pos++
		return sqlConst{kind: valUnknown}
	case tokWord:
		switch t.upper {
		case "TRUE":
			p.pos++
			return sqlConst{kind: valBool, b: true}
		case "FALSE":
			p.pos++
			return sqlConst{kind: valBool, b: false}
		case "NULL":
			p.pos++
			return sqlConst{kind: valNull}
		case "CASE":
			p.skipCaseExpr()
			return sqlConst{kind: valUnknown}
		case "INTERVAL":
			p.pos++
			if !p.eof() && (p.peek().kind == tokString || p.peek().kind == tokNumber) {
				p.pos++
			}
			if !p.eof() && p.peek().kind == tokWord && !p.atBoolBoundary() {
				p.pos++
			}
			return sqlConst{kind: valUnknown}
		case "OR", "AND":
			return sqlConst{kind: valUnknown}
		default:
			p.pos++
			if !p.eof() && p.peek().kind == tokLParen {
				_, _, next, _ := parenGroupRange(p.toks, p.pos)
				p.pos = next
			}
			return sqlConst{kind: valUnknown}
		}
	default:
		if !p.atBoolBoundary() {
			p.pos++
		}
		return sqlConst{kind: valUnknown}
	}
}
