# Step 2 for a Python area

A Python area has a root `pyproject.toml`, `setup.py` or `requirements*.txt` and changed `.py` files.
`pm` exits 1 there (no `package.json`), so run the Python layer yourself and report the real output.

```bash
PY=python3; [ -x .venv/bin/python ] && PY=.venv/bin/python
mapfile -t FILES < <({ git -c core.quotePath=false diff --name-only --diff-filter=AMRC "$BASE" -- '*.py'; git -c core.quotePath=false ls-files --others --exclude-standard -- '*.py'; } | while IFS= read -r f; do [ -f "$f" ] && printf '%s\n' "$f"; done)
PYTHONPYCACHEPREFIX="${TMPDIR:-/tmp}/znf-ship-pycache" $PY -m compileall -q "${FILES[@]}"
```

- Ruff config present (`ruff.toml`, `.ruff.toml` or `[tool.ruff]` in `pyproject.toml`): also `ruff check "${FILES[@]}"` (prefer `.venv/bin/ruff`).
- No ruff config: say so on the board; never write a lint pass you did not run.
- `$PY` or the configured linter missing (the gate also falls back to flake8 when only a flake8 config exists): write `skipped: <tool> unavailable` on the board, never a pass. The gate records it as a LOW skip; it does not block.
- `znf:review`'s mechanical gate runs the same layer even under `STATIC_OK=1`; it never replaces this step.
