---
name: explain-plan
description: Use when a diff adds or changes a DB query — the mandatory two-tier DB-perf gate. Runs a static scan (no DB needed) plus a per-query explain plan, and classifies findings BLOCKING (surface as must-fix at ship) vs ADVISORY. Degrades cleanly when the DB is unreachable.
argument-hint: "[base..head | file paths of the changed queries]"
allowed-tools: Read Grep Bash(zenify db-read *) Bash(zenify db-perf *) Bash(git diff *)
context: fork
model: sonnet
background: false
---

# znf:explain-plan — two-tier DB-perf gate

**Announce:** "Using znf:explain-plan to run the two-tier DB-perf gate on this diff."

This skill runs in a forked context: the argument names the diff range or the changed files (the argument is the text after the skill name);
when empty, scan `origin/staging..HEAD` in the current directory. Return the full `## DB-Perf`
block verbatim — the caller reads it, not a summary of it.

A query missing a usable index, an unbounded list, a missing tenant filter, or a deep skip is
**invisible on dev data** and only bites at production volume. This gate combines a static scan
(text-detectable anti-patterns, no DB) with a dynamic explain (COLLSCAN / scan-ratio / SORT), and
classifies each finding **BLOCKING** or **ADVISORY**. Static findings run even with no DB.

## Step 1 — static layer (always runs, no DB)

```bash
zenify db-perf --json           # scans origin/staging..HEAD by default
```

Read the JSON `findings[]`: each has `tier` (BLOCKING/ADVISORY/WAIVED), `signal`, `file`, `line`,
`collection`, `hint`. `unscanned_files` non-empty: write "coverage: unsupported stack (not
applicable)" with that file list, also beside findings — never "no query in this diff"; with
`sites_scanned == 0` stop there. If both are empty, write "no query in this diff" and stop cleanly.

Python is read too: SQLAlchemy (`select(`, `.query(`, `.filter(`, `session.execute(text(...))`), raw SQL
strings and alembic `op.*` calls (signals `sa-*`, `migration-*`). A migration touching a table listed
in `large_tables` (knowledge-store `db-collections.json`) is BLOCKING; without the list it is ADVISORY.
A Python file with no such site is still reported in `unscanned_files`. Waive with `# znf:db-perf-ok: <reason>`. The scan sees added lines only: a changed line inside an existing multi-line statement whose opening line is not in the diff is not covered, so read that query by hand.

## Step 2 — dynamic layer (only if the DB is reachable)

```bash
command -v zenify >/dev/null || echo "dynamic layer skipped: no zenify db-read on PATH"
```

For each query call-site, identify the **real** collection (list it from the DB, never guess) and
run the plan. If `zenify db-read` is missing or times out, print **"dynamic layer skipped: DB unreachable"**
and keep only the static findings — never fail.

```bash
zenify db-read explain <real-name> --filter '<json>'      # add --sort '<json>' if the query sorts
zenify db-read explain <real-name> --pipeline '<json>'    # for an aggregate
zenify db-read sql  'EXPLAIN ANALYZE <real-statement>'
```

**Measure volume where it bites.** Dev data hides the problem, so read production volume too,
with `--prd` before the subcommand (`zenify db-read --prd count <real-name>`). On `--prd`, every
role — lead included — runs only `count`, `stats` and a plan that does not execute: SQL
`EXPLAIN SELECT` (no `ANALYZE`); Mongo `explain` only under `role=dev`, where the broker caps it
at `queryPlanner` (for a lead it executes the query, so skip it). Read the winning stage and
index from prd; take `executionStats` / `EXPLAIN ANALYZE` and the scan ratio from staging. Dev
limits: `znf:_shared/evidence-sources` (Role dev on production). Say which
environment each number came from.

## Step 3 — dynamic rubric (two-tier)

Read `executionStats` from `zenify db-read explain` (it runs the read query, max 30 s): `stage`, `nReturned`, `totalDocsExamined`, `totalKeysExamined`.
For SQL the full-scan marker depends on the engine: **MySQL** `EXPLAIN` shows `type=ALL` on the
row for that table; **Postgres** shows `Seq Scan`. Do not look for `Seq Scan` in MySQL output.

| Plan shows | Tier |
|---|---|
| `IXSCAN`, ratio `totalDocsExamined/nReturned` ≤ 10 | ok |
| `COLLSCAN` on a large collection (`zenify db-read count` > 100k) | BLOCKING |
| `type=ALL` (MySQL) or `Seq Scan` (Postgres) on a large table | BLOCKING |
| scan-ratio > 100 | BLOCKING |
| scan-ratio 10–100 | ADVISORY |
| `SORT` stage present despite `IXSCAN` (ESR violation) | ADVISORY |
| `$lookup` whose foreign collection shows `COLLSCAN` | ADVISORY |

**An index existing ≠ an index being used.** A COLLSCAN can still happen with an index present
(wrong compound order, `$in`/`$or`, non-selective field, `$ne`/`$nin`). Read the actual `IXSCAN`
in the plan; do not infer it.

## Step 4 — merged two-tier verdict

Print one block `## DB-Perf` merging static + dynamic findings, ordered BLOCKING first. Open with
exactly one of:

- "Advisory — no BLOCKING finding." (only advisory/waived), or
- "BLOCKING — <N> finding(s) must be fixed or waived before ship."

One line per finding: `<tier> · <signal> · <file:line> · <collection> · <hint>`. A WAIVED finding
prints its logged reason. This block is what `ship` reads to decide whether to block completion; a
BLOCKING finding that is not waived means ship does not complete.
