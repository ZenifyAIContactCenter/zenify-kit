# Step 2: declared checks, then the Python layer

## First: repo-declared checks (any language)

A repo declares its own lint/test/type commands in `.claude/worktree.json` under `checks` (`zenify wt checks --help`). Run:

```bash
zenify wt checks; echo "exit=$?"
```

- Lines `<name><TAB><run>`, exit 0: run each `run` from the repo root, exactly as written, and report its real output. One `✅/❌ <name>` board line per check, with the fingerprint. Never swap in a command of your own.
- Empty stdout, exit 0: the repo declares checks but none covers the changed files. Say so on the board; never write a pass.
- Exit 3: the repo declares no `checks`. Fall back to the usual step 2: `pm run lint`/`build` for a Node area, the Python layer below for a Python area.
- Any other exit: the declaration is broken (the message names the entry). Fix `worktree.json` or report it; never fall back silently.
- A declared command that is missing in this checkout (tool not installed) is `skipped: <tool> unavailable` on the board, never a pass.

## Python area fallback

A Python area has a root `pyproject.toml`, `setup.py` or `requirements*.txt` and changed `.py` files.
`pm` exits 1 there (no `package.json`), so run the Python layer yourself and report the real output.

```bash
BASE=${BASE:-$(git merge-base "$(zenify wt base)" HEAD)}; git rev-parse --verify -q "$BASE" >/dev/null || { echo "BASE unresolved"; exit 1; }
PY=python3; [ -x .venv/bin/python ] && PY=.venv/bin/python
FILES=(); while IFS= read -r f; do [ -f "$f" ] && FILES+=("$f"); done < <({ git -c core.quotePath=false diff --name-only --diff-filter=AMRC "$BASE" -- '*.py'; git -c core.quotePath=false ls-files --others --exclude-standard -- '*.py'; })
[ ${#FILES[@]} -gt 0 ] || { echo "no changed .py"; exit 0; }
PYTHONPYCACHEPREFIX="${TMPDIR:-/tmp}/znf-ship-pycache" $PY -m compileall -q "${FILES[@]}"
```

- Ruff config present (`ruff.toml`, `.ruff.toml` or `[tool.ruff]` in `pyproject.toml`): also `ruff check "${FILES[@]}"` (prefer `.venv/bin/ruff`).
- No ruff config: say so on the board; never write a lint pass you did not run.
- `$PY` or the configured linter missing (the gate also falls back to flake8 when only a flake8 config exists): write `skipped: <tool> unavailable` on the board, never a pass. The gate records it as a LOW skip; it does not block.
- `znf:review`'s mechanical gate runs the same layer even under `STATIC_OK=1`; it never replaces this step.
