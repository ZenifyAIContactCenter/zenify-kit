package dbperf

import (
	"regexp"
	"strconv"
	"strings"
)

// Python scan: SQLAlchemy queries, raw SQL strings and alembic migration ops.
// Line-local like the Mongo scan: a chain split over several lines is judged
// per line, so every signal here is ADVISORY unless a number or a configured
// large table makes it certain.
var (
	pySelectRe = regexp.MustCompile(`(?:^|[^.\w])(?:sa\.|sqlalchemy\.)?select\(`)
	pyQueryRe  = regexp.MustCompile(`\.(?:query|filter|filter_by|exec_driver_sql)\(`)
	pyTextRe   = regexp.MustCompile(`\btext\(\s*[fFrRbB]{0,2}["']`)
	pySQLStrRe = regexp.MustCompile(`(?i)["'](?:\s*)(?:SELECT\s.+\sFROM\s|UPDATE\s+\S+\s+SET\s|DELETE\s+FROM\s|ALTER\s+TABLE\s|CREATE\s+(?:UNIQUE\s+)?INDEX\s)`)
	pyOpRe     = regexp.MustCompile(`\bop\.(create_index|drop_index|add_column|drop_column|alter_column|create_table|drop_table|create_foreign_key|create_unique_constraint|drop_constraint|batch_alter_table|rename_table|bulk_insert|execute)\(`)

	pyOffsetRe   = regexp.MustCompile(`(?i)\.offset\(\s*(\d+)\s*\)|\bOFFSET\s+(\d+)\b`)
	pyListRe     = regexp.MustCompile(`\.all\(\)|\.order_by\(|(?i:\bORDER\s+BY\b)`)
	pyLimitRe    = regexp.MustCompile(`(?i)\.limit\(|\bLIMIT\b|\.first\(\)|\.one(?:_or_none)?\(\)|\.scalar(?:_one)?(?:_or_none)?\(\)|\bsession\.get\(`)
	pyWildcardRe = regexp.MustCompile(`(?i)\.i?like\(\s*[fF]?["']%|\bLIKE\s+[fF]?['"]%`)
	pySelStarRe  = regexp.MustCompile(`(?i)\bSELECT\s+\*`)
	pyIndexRe    = regexp.MustCompile(`\bop\.create_index\(|(?i:\bCREATE\s+(?:UNIQUE\s+)?INDEX\b)`)
	pyAlterRe    = regexp.MustCompile(`\bop\.(?:alter_column|batch_alter_table|create_foreign_key|create_unique_constraint)\(|(?i:\bALTER\s+TABLE\b|\bMODIFY\s+COLUMN\b)`)
	pyDMLRe      = regexp.MustCompile(`(?i)\bUPDATE\s+\S+\s+SET\b|\bDELETE\s+FROM\b|\bop\.bulk_insert\(`)
	pyCreateRe   = regexp.MustCompile(`\bop\.create_table\(`)
	pyMigPathRe  = regexp.MustCompile(`(?i)(?:^|/)(?:alembic|migrations?)/`)
	pySQLTableRe = regexp.MustCompile(`(?i)\b(?:ALTER\s+TABLE|UPDATE|DELETE\s+FROM|INSERT\s+INTO|\bON)\s+[` + "`" + `"]?(?:\w+[` + "`" + `"]?\.[` + "`" + `"]?)?(\w+)`)
	pyQuotedRe   = regexp.MustCompile(`["'](\w+)["']|\b(None)\b`)
)

// pyNameFirstOp lists ops whose first argument is a constraint/index name, the table second.
var pyNameFirstOp = map[string]bool{"create_index": true, "drop_index": true, "create_foreign_key": true, "create_unique_constraint": true, "drop_constraint": true}

// isPySite reports whether an added Python line holds a query or migration op.
func isPySite(text string) bool {
	return pySelectRe.MatchString(text) || pyQueryRe.MatchString(text) ||
		pyTextRe.MatchString(text) || pySQLStrRe.MatchString(text) || pyOpRe.MatchString(text)
}

// pyCtx tracks the statement opened by the last Python site so that the lines
// that continue it (an open paren, or a leading `.`) are scanned with it.
type pyCtx struct {
	file  string
	line  int // last scanned line of the statement
	depth int // open parens left after that line
	op    bool
	idx   int // which quoted literal of the op is the table: 1 for (name, table, ...), else 0
	seen  int // quoted literals consumed so far in this op
}

func parenDelta(t string) int { return strings.Count(t, "(") - strings.Count(t, ")") }

func (c *pyCtx) continues(a AddedLine) bool {
	return a.File == c.file && a.Line == c.line+1 && (c.depth > 0 || strings.HasPrefix(strings.TrimSpace(a.Text), "."))
}

// isPyCode reports whether a line is code (not a comment).
func isPyCode(t string) bool { return !strings.HasPrefix(strings.TrimSpace(t), "#") }

// scanPython classifies one added Python line; it reports whether it was a site.
func scanPython(a AddedLine, cfg Config, c *pyCtx, add func(Tier, string, string, string)) bool {
	t := a.Text
	if !isPyCode(t) {
		return false
	}
	if !isPySite(t) {
		if c.continues(a) { // continuation line of a formatted chain / multi-line call
			scanContinuation(a, cfg, c, add)
			c.line, c.depth = a.Line, c.depth+parenDelta(t)
		}
		return false
	}
	*c = pyCtx{file: a.File, line: a.Line, depth: parenDelta(t)}
	if m := pyOpRe.FindStringSubmatch(t); m != nil && !pyCreateRe.MatchString(t) {
		c.op = true
		if pyNameFirstOp[m[1]] {
			c.idx = 1
		}
	}
	if m := pyOffsetRe.FindStringSubmatch(t); m != nil {
		n, _ := strconv.Atoi(m[1] + m[2])
		if n > cfg.SkipLarge {
			add(Blocking, "sa-offset-deep", "", "deep pagination: dùng keyset (id > last_id) thay cho OFFSET lớn") //znf:allow-lang
		}
	}
	if pyListRe.MatchString(t) && !pyLimitRe.MatchString(t) {
		add(Advisory, "sa-unbounded-list", "", ".all()/ORDER BY không có LIMIT trên dòng này: giới hạn số dòng (bỏ qua nếu LIMIT ở dòng sau)") //znf:allow-lang
	}
	if pyWildcardRe.MatchString(t) {
		add(Advisory, "sa-leading-wildcard", "", "LIKE bắt đầu bằng %: không dùng được index") //znf:allow-lang
	}
	if pySelStarRe.MatchString(t) {
		add(Advisory, "sa-select-star", "", "SELECT *: chỉ lấy cột cần dùng") //znf:allow-lang
	}
	// migration-* signals need a migration context: an alembic op, or a file under a migrations dir.
	// App code that runs an UPDATE/ALTER through text() is not a migration.
	if !c.op && !pyOpRe.MatchString(t) && !pyMigPathRe.MatchString(a.File) {
		return true
	}
	large := largeTableOn(t, cfg, c)
	switch {
	case (c.op || pyIndexRe.MatchString(t) || pyAlterRe.MatchString(t) || pyDMLRe.MatchString(t)) && large != "":
		add(Blocking, "migration-large-table", large, "migration chạm bảng lớn (large_tables): khóa/rewrite bảng — chạy ngoài giờ, dùng online DDL hoặc batch") //znf:allow-lang
	case pyIndexRe.MatchString(t):
		add(Advisory, "migration-index", "", "tạo index: build lâu và có thể khóa trên bảng lớn — xác nhận kích thước bảng trước") //znf:allow-lang
	case pyAlterRe.MatchString(t):
		add(Advisory, "migration-alter", "", "ALTER/đổi cột có thể rewrite bảng lớn — xác nhận kích thước bảng và ALGORITHM") //znf:allow-lang
	case pyDMLRe.MatchString(t):
		add(Advisory, "migration-bulk-dml", "", "UPDATE/DELETE hàng loạt trong migration: chia batch, kiểm WHERE") //znf:allow-lang
	}
	return true
}

// scanContinuation applies the numeric/text signals to a line that follows a site.
func scanContinuation(a AddedLine, cfg Config, c *pyCtx, add func(Tier, string, string, string)) {
	t := a.Text
	if c.op {
		if large := largeTableOn(t, cfg, c); large != "" {
			add(Blocking, "migration-large-table", large, "migration chạm bảng lớn (large_tables): khóa/rewrite bảng — chạy ngoài giờ, dùng online DDL hoặc batch") //znf:allow-lang
		}
	}
	if pyListRe.MatchString(t) && !pyLimitRe.MatchString(t) {
		add(Advisory, "sa-unbounded-list", "", ".all()/ORDER BY không có LIMIT trên dòng này: giới hạn số dòng (bỏ qua nếu LIMIT ở dòng sau)") //znf:allow-lang
	}
	if m := pyOffsetRe.FindStringSubmatch(t); m != nil {
		if n, _ := strconv.Atoi(m[1] + m[2]); n > cfg.SkipLarge {
			add(Blocking, "sa-offset-deep", "", "deep pagination: dùng keyset (id > last_id) thay cho OFFSET lớn") //znf:allow-lang
		}
	}
	if pyWildcardRe.MatchString(t) {
		add(Advisory, "sa-leading-wildcard", "", "LIKE bắt đầu bằng %: không dùng được index") //znf:allow-lang
	}
	if pySelStarRe.MatchString(t) {
		add(Advisory, "sa-select-star", "", "SELECT *: chỉ lấy cột cần dùng") //znf:allow-lang
	}
}

// largeTableOn returns the configured large table an alembic op or a raw SQL
// statement on this line names. Only the table argument of an op is compared
// (not the index name or a column), and raw SQL only after its table keyword.
func largeTableOn(text string, cfg Config, c *pyCtx) string {
	if len(cfg.LargeTables) == 0 {
		return ""
	}
	if c.op {
		for _, m := range pyQuotedRe.FindAllStringSubmatch(text, -1) {
			if c.seen == c.idx && m[1] != "" && inListFold(m[1], cfg.LargeTables) {
				c.seen++
				return m[1]
			}
			c.seen++
		}
	}
	for _, m := range pySQLTableRe.FindAllStringSubmatch(text, -1) {
		if inListFold(m[1], cfg.LargeTables) {
			return m[1]
		}
	}
	return ""
}

func inListFold(name string, list []string) bool {
	for _, x := range list {
		if strings.EqualFold(name, x) {
			return true
		}
	}
	return false
}
