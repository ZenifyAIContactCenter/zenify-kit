# Infra branch: verify on the local env, not a dev server

Read when `zenify infra target --json` says `use: infra` or exits non-zero. In this branch there is
no `wt.port`, no `wt wire` and no dev server: the env built from your worktrees is what you verify.

## 1. Decide the target

```bash
zenify infra target --json
```

- `use: host` → go back to Step 1 of `SKILL.md` and follow the dev-server flow.
- Non-zero exit → **stop**. Quote its stderr verbatim and point the user at `/znf:doctor --infra`.
  Do **not** start a dev server instead: the platform is on but unhealthy, and a host server would
  verify something other than what the env runs.
- `use: infra` → step 2.

## 2. Deploy the worktree

Run from inside the worktree:

```bash
zenify infra deploy --local --json
```

`status: failed` → **stop** and report its `error` verbatim.

## 3. Check the env runs your tree

The JSON's `tree` maps each repo whose image was built from its worktree to a 10-char fingerprint.

The repo you are changing must be a key of `tree`. Missing → it is not in the env's profile: run
`zenify infra deploy --local --json --profile full` once; still missing → **stop** and report it.

For every repo in `tree`, compute `fp` inside that repo's worktree for the same slug (the `slug` from
step 1). The worktree is `<workspace>/repos/<repo>/<worktreeDir>/<slug>`, where `worktreeDir` comes
from that repo's `.claude/worktree.json` (default `.worktrees`). Use the formula `/ship` uses:

```bash
{ git rev-parse HEAD; git diff HEAD; git status --porcelain -uall; } | git hash-object --stdin | cut -c1-10
```

Any mismatch → the tree changed after the build: run step 2 once more. Still a mismatch → **stop**
and report which repo, the `tree` value and your `fp`.

## 4. Report the URL

- The URL handed to the caller (`znf:ui-verifier`, `visual check`, e2e) is `urls.web`.
- The seed login is `login`.
- `zenify e2e login --url` accepts only localhost hosts for now, so a verifier that must log in on
  `urls.web` returns BLOCKED: report that verdict as is; never swap in a dev server to get past it.
- `zenify browser` on the host already trusts the env's CA, so `znf:ui-verifier` opens `urls.web`
  directly — no proxy, no certificate flag.

Then exercise the changed path and quote what came back, as in Step 6 of `SKILL.md`.
