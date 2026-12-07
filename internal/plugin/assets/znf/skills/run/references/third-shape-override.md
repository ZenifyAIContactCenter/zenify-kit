# Third shape: per-worktree config override

**For the third shape, write a gitignored per-worktree override — never reach for an env var.**
node-config loads `local.EXT` after `default.EXT` (`node_modules/config/lib/config.js:457`), and
nothing creates that file for you: **this is `/run`'s job on every launch**.

```bash
# write it when absent, or when it disagrees with the port wt allocated
printf 'service:\n  hub:\n    port: %s\n' "$(git config --get wt.port)" > config/local.yml
NODE_ENV=development node -e 'console.log(require("config").get("service.hub.port"))'
```

Check `git status --porcelain` — if the override shows as a change it is **not** gitignored here
and would dirty the branch; stop and say so. Confirm at the config layer *and* at the socket.
**Never teach the config library to read env variables** — that is a deployment change disguised as
a dev fix (`port-wiring-rationale.md`).
