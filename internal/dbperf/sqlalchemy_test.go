package dbperf

import "testing"

func py(file, text string) []AddedLine { return []AddedLine{{File: file, Line: 7, Text: text}} }

func TestSQLAlchemyDeepOffsetIsBlocking(t *testing.T) {
	for _, line := range []string{
		"rows = session.execute(select(Bot).offset(5000).limit(20))",
		`rows = session.execute(text("SELECT id FROM bots ORDER BY id LIMIT 20 OFFSET 5000"))`,
	} {
		r := ScanStatic(py("app/r.py", line), Defaults())
		if r.SitesScanned != 1 || !hasSignal(r, "sa-offset-deep", Blocking) {
			t.Fatalf("%q: want sa-offset-deep BLOCKING: %+v", line, r)
		}
	}
	r := ScanStatic(py("app/r.py", "q = db.session.query(Bot).offset(20).limit(20)"), Defaults())
	if hasSignal(r, "sa-offset-deep", Blocking) {
		t.Fatal("small offset must not be flagged")
	}
}

func TestSQLAlchemyAdvisories(t *testing.T) {
	cases := []struct{ line, sig string }{
		{"bots = db.session.query(Bot).filter(Bot.brand_id == b).all()", "sa-unbounded-list"},
		{"stmt = select(Bot).order_by(Bot.id)", "sa-unbounded-list"},
		{`stmt = select(Bot).where(Bot.name.ilike(f"%{q}%"))`, "sa-leading-wildcard"},
		{`session.execute(text("SELECT * FROM bots WHERE id = :i"), {"i": 1})`, "sa-select-star"},
	}
	for _, c := range cases {
		r := ScanStatic(py("app/r.py", c.line), Defaults())
		if !hasSignal(r, c.sig, Advisory) {
			t.Errorf("%q: want %s ADVISORY: %+v", c.line, c.sig, r.Findings)
		}
	}
	r := ScanStatic(py("app/r.py", "bot = db.session.query(Bot).filter(Bot.id == i).first()"), Defaults())
	if r.SitesScanned != 1 || len(r.Findings) != 0 {
		t.Fatalf(".first() lookup is a clean site: %+v", r)
	}
}

func TestAlembicOps(t *testing.T) {
	f := "alembic/versions/ab12_x.py"
	cases := []struct{ line, sig string }{
		{`    op.create_index("ix_goal_bot", "goals", ["bot_id"])`, "migration-index"},
		{`    op.alter_column("goals", "created_at", type_=sa.Double())`, "migration-alter"},
		{`    op.execute("UPDATE intent SET status = 'disabled' WHERE kind = 'x'")`, "migration-bulk-dml"},
		{`    op.execute("ALTER TABLE goals MODIFY COLUMN x DOUBLE NOT NULL")`, "migration-alter"},
	}
	for _, c := range cases {
		r := ScanStatic(py(f, c.line), Defaults())
		if r.SitesScanned != 1 || !hasSignal(r, c.sig, Advisory) {
			t.Errorf("%q: want %s ADVISORY: %+v", c.line, c.sig, r)
		}
	}
	// a plain add_column is a site (so the gate is not "no query") but raises nothing
	r := ScanStatic(py(f, `    op.add_column("goals", sa.Column("x", sa.Integer(), nullable=True))`), Defaults())
	if r.SitesScanned != 1 || len(r.Findings) != 0 {
		t.Fatalf("add_column: %+v", r)
	}
}

func TestMigrationOnLargeTableIsBlocking(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	r := ScanStatic(py("alembic/versions/x.py", `    op.create_index("ix_room", "chat_traces", ["room_id"])`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("want migration-large-table BLOCKING: %+v", r.Findings)
	}
	r = ScanStatic(py("alembic/versions/x.py", `    op.execute("ALTER TABLE chat_traces ADD COLUMN y INT")`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("raw ALTER TABLE: want BLOCKING: %+v", r.Findings)
	}
	r = ScanStatic(py("alembic/versions/x.py", `    op.create_index("ix_a", "small_tbl", ["a"])`), cfg)
	if hasSignal(r, "migration-large-table", Blocking) {
		t.Fatal("non-large table must stay advisory")
	}
}

func TestPythonWaiveWithHash(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	r := ScanStatic(py("alembic/versions/x.py", `    op.create_index("ix", "chat_traces", ["a"])  # znf:db-perf-ok: empty table on prd`), cfg)
	if !hasSignal(r, "migration-large-table", Waived) {
		t.Fatalf("want WAIVED: %+v", r.Findings)
	}
}

func TestFormattedChainContinuationLines(t *testing.T) {
	added := []AddedLine{
		{File: "app/r.py", Line: 10, Text: "    stmt = (select(Bot)"},
		{File: "app/r.py", Line: 11, Text: "        .order_by(Bot.id)"},
		{File: "app/r.py", Line: 12, Text: "        .offset(5000)"},
		{File: "app/far.py", Line: 90, Text: "        .offset(5000)"},
	}
	r := ScanStatic(added, Defaults())
	if r.SitesScanned != 1 || !hasSignal(r, "sa-offset-deep", Blocking) {
		t.Fatalf("continuation offset must block: %+v", r)
	}
	for _, f := range r.Findings {
		if f.File == "app/far.py" {
			t.Fatal("line with no preceding site must not be scanned")
		}
	}
}

func TestLargeTableCreateDropAndCase(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"Chat_Traces"}
	r := ScanStatic(py("alembic/versions/x.py", `    op.create_table("chat_traces", sa.Column("id", sa.Integer()))`), cfg)
	if hasSignal(r, "migration-large-table", Blocking) {
		t.Fatal("create_table must not be BLOCKING")
	}
	r = ScanStatic(py("alembic/versions/x.py", `    op.execute("ALTER TABLE db.chat_traces ADD COLUMN y INT")`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("schema-qualified, case-insensitive: want BLOCKING: %+v", r.Findings)
	}
}

func TestMultiLineMigrationLargeTable(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	added := []AddedLine{
		{File: "alembic/versions/x.py", Line: 5, Text: "    op.create_index("},
		{File: "alembic/versions/x.py", Line: 6, Text: `        "ix_room", "chat_traces", ["room_id"],`},
		{File: "alembic/versions/x.py", Line: 7, Text: "    )"},
	}
	if r := ScanStatic(added, cfg); !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("multi-line op must be BLOCKING: %+v", r.Findings)
	}
}

func TestDropTableOnLargeTableBlocks(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	r := ScanStatic(py("alembic/versions/x.py", `    op.drop_table("chat_traces")`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("drop_table on a large table: %+v", r.Findings)
	}
}

func TestUnrelatedOffsetAfterClosedStatementNotFlagged(t *testing.T) {
	added := []AddedLine{
		{File: "app/r.py", Line: 10, Text: "    rows = session.query(Bot).all()"},
		{File: "app/r.py", Line: 11, Text: "    image.offset(5000)"},
	}
	if r := ScanStatic(added, Defaults()); hasSignal(r, "sa-offset-deep", Blocking) {
		t.Fatalf("closed statement must not extend: %+v", r.Findings)
	}
}

func TestContinuationListAndCommentCoverage(t *testing.T) {
	added := []AddedLine{
		{File: "app/r.py", Line: 10, Text: "    stmt = (select(Bot)"},
		{File: "app/r.py", Line: 11, Text: "        .order_by(Bot.id)"},
	}
	if r := ScanStatic(added, Defaults()); !hasSignal(r, "sa-unbounded-list", Advisory) {
		t.Fatalf("continuation order_by: %+v", r.Findings)
	}
	c := []AddedLine{{File: "app/c.py", Line: 1, Text: "# example: select(Bot)"}}
	if got := UnscannedFiles(c); len(got) != 1 {
		t.Fatalf("comment-only file must stay unscanned: %v", got)
	}
}

func TestLargeTableMatchesTableArgOnly(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"users"}
	r := ScanStatic(py("alembic/versions/x.py", `    op.create_index("ix_small_users", "small_tbl", ["users"])`), cfg)
	if hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("column/index name is not the table: %+v", r.Findings)
	}
	r = ScanStatic(py("alembic/versions/x.py", `    op.create_index("ix_u", "users", ["a"])`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("table arg must match: %+v", r.Findings)
	}
}

func TestAppSQLIsNotMigration(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	r := ScanStatic(py("app/svc.py", `    session.execute(text("UPDATE chat_traces SET status = :s WHERE id = :i"))`), cfg)
	if len(r.Findings) != 0 {
		t.Fatalf("app UPDATE is not a migration: %+v", r.Findings)
	}
	r = ScanStatic(py("alembic/versions/x.py", `    conn.execute(text("UPDATE chat_traces SET status = 'a'"))`), cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("UPDATE in a migration file on a large table: %+v", r.Findings)
	}
}

func TestNoneNameArgAndOpExecuteAndQuotedSchema(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"users"}
	for _, line := range []string{
		`    op.create_index(None, "users", ["email"])`,
		`    op.execute("ALTER TABLE users ADD COLUMN x INT")`,
		`    op.execute('ALTER TABLE "public"."users" ADD COLUMN x INT')`,
	} {
		r := ScanStatic(py("db/versions/x.py", line), cfg)
		if !hasSignal(r, "migration-large-table", Blocking) {
			t.Errorf("%q: want BLOCKING: %+v", line, r.Findings)
		}
	}
}

func TestOpExecuteSQLLiteralIsNotATableArg(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"users"}
	r := ScanStatic(py("db/versions/x.py", `    op.execute("UPDATE small SET kind = 'users'")`), cfg)
	if hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("literal inside SQL is not a table: %+v", r.Findings)
	}
}

func TestMultiLineOpExecuteKeepsMigrationContext(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"users"}
	added := []AddedLine{
		{File: "db/versions/x.py", Line: 5, Text: "    op.execute("},
		{File: "db/versions/x.py", Line: 6, Text: `        "ALTER TABLE users ADD COLUMN x INT"`},
		{File: "db/versions/x.py", Line: 7, Text: "    )"},
	}
	r := ScanStatic(added, cfg)
	if !hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("multi-line execute: want BLOCKING: %+v", r.Findings)
	}
	r = ScanStatic(added, Defaults())
	if !hasSignal(r, "migration-alter", Advisory) {
		t.Fatalf("multi-line execute without large_tables: want migration-alter: %+v", r.Findings)
	}
}

func TestModuleConstantTableResolved(t *testing.T) {
	cfg := Defaults()
	cfg.LargeTables = []string{"chat_traces"}
	added := []AddedLine{
		{File: "alembic/versions/x.py", Line: 20, Text: `_TABLE = "chat_traces"`},
		{File: "alembic/versions/x.py", Line: 21, Text: `_INDEX = "ix_room"`},
		{File: "alembic/versions/x.py", Line: 30, Text: `        op.create_index(_INDEX, _TABLE, ["chat_room_id"])`},
		{File: "alembic/versions/x.py", Line: 31, Text: `        op.drop_index(_INDEX, table_name=_TABLE)`},
	}
	r := ScanStatic(added, cfg)
	n := 0
	for _, f := range r.Findings {
		if f.Signal == "migration-large-table" && f.Tier == Blocking && f.Collection == "chat_traces" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("want 2 BLOCKING via constants, got %d: %+v", n, r.Findings)
	}
	// a constant naming a different table must not match
	added[0].Text = `_TABLE = "small"`
	if r := ScanStatic(added, cfg); hasSignal(r, "migration-large-table", Blocking) {
		t.Fatalf("constant resolves to small: %+v", r.Findings)
	}
}
