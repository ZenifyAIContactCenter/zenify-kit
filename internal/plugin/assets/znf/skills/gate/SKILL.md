---
name: gate
description: Cross-repo contract gate for a polyrepo workspace. Run automatically right after editing anything shared across services — a DB collection/table, a pub/sub channel, an inter-service HTTP endpoint, or a queue. Read-only and safe to run on its own; also invoked manually with a resource name.
argument-hint: "[collection | channel | endpoint | queue name]"
allowed-tools: Grep Read Bash(grep *) Bash(rg *) Bash(zenify *) Agent
---

Verify the shared resource named by the argument (default: the one you just edited). The argument is the text after the skill name.

Tool names for each action: `znf:_shared/harness-tools` (harness mapping table).

## 1. Find every usage across the polyrepo

**Never guess which repos "look relevant."** Run the participants command to get the real,
current set — a repo silently added or dropped from the shared store shows up here without
anyone updating this file:

```bash
zenify gate participants --json
```

This merges two sources (team-maintained store list + any repo whose `worktree.json` declares
`gate.sharedStore=true`) into one participant list, each entry carrying `accessPatterns` (how
that repo reaches the shared store) and `dbAccessor` (its read-only query tool, if configured).
A participant with a `contracts` field has a contract registry: run `zenify gate contracts <path|stream|enum|ENV>` first
(`--registry <file>`: unmerged copy); open each `OTHER END` row. See `references/escalation-and-fanout.md`.

Sweep against **this output**, not any list written into this file — a repo that reacts to
*every* document change (a CDC subscriber) is the participant a hand-maintained list drops first.
Full sourcing details: `references/escalation-and-fanout.md`.

**Grepping the resource name alone finds the definition site and nothing else.** The resource
literal appears once per repo; every reader reaches it through a model/registry symbol. Do
three passes per repo, using that repo's `accessPatterns` to know which of these apply:

1. **Definition** — where the resource name is declared (a schema/collection declaration, a
   route registration, a queue name constant). If no explicit name is declared, the
   framework may derive one from a class/module name — check before assuming a 1:1 name match.
2. **Model/registry-symbol usage — this is where all the volume is, and the pass usually
   skipped:** whatever access pattern(s) that repo's `accessPatterns` name — e.g. a DI
   injection pattern (`InjectModel(Class)`-style), a central registry object that fans out to
   many call sites, or the class/variable the resource resolves to at the call site.
3. **Raw driver and pipelines** — direct driver calls that bypass the model/registry layer
   entirely, plus the bare field name inside aggregation/pipeline stage strings, which no
   static analysis can see.

Do not report "no usages" on the strength of pass 1.

### Run the sweeps concurrently — one `Explore` agent per participant repo

This is the slowest step in every pipeline that calls it, and it parallelises perfectly: the
participant repos are independent, so nothing found in one changes how another is searched.

**Dispatch all participants in a SINGLE message, each with `model: 'sonnet'`.** The single
message is what makes them concurrent — one message each runs them in sequence and buys
nothing but the same wait. Name the model: `Explore` pins none, and running N agents through
three `rg` passes at the top tier is overkill. The work is pattern matching against fixed
patterns given to them — sonnet's case exactly.

Give each agent exactly one repo path, the resource name, that repo's `accessPatterns`, **all
three passes above verbatim**, and this output contract:

```
Repo: <path>
Definition:      <file:line, or "none">
Model symbol:    <the Class / registry key it resolved to, or "none">
Readers/writers: <file:line per hit — path and line only, no code dumps>
Pipeline stages: <file:line where the field appears inside pipeline/aggregation stages>
Cannot enumerate by grep: <anything dynamic, or "none">
```

A **map** delegates cleanly; **evidence** (step 3) stays inline. Why: `references/escalation-and-fanout.md`.

**Two things that must survive the fan-out:**

- **Never let an agent decide its own repo is irrelevant.** Each returns a result for its repo,
  including `none`. The participant set comes from `zenify gate participants`, not judgement —
  a change-stream-style subscriber (if the workspace has one) reacts to every document change
  and breaks first.
- **Ask each participant for its report by name.** A lost report reads exactly like a repo with
  no hits, and only one is safe to act on (house rule #3). A missing report means this gate is
  **incomplete**, not clean — say so rather than reporting N repos checked.

## 2. Analyze by resource type
- **DB collection/table**: for each hit, note which fields it reads/writes. Does your change break any reader?
- **Pub/sub channel**: find the publisher and the subscriber; compare the payload shape on both sides.
- **HTTP endpoint**: find the route definition (server) and every caller (possibly another repo); compare request/response shape.
- **Queue**: find the producer (add job) and consumer (worker); compare job payload.

## 3. Verify names and fields against REAL data (anti-fabrication — required for DB resources)

Do **not** trust a collection/table name or a field name from code or docs.

**Resolve the real name first — never type one from memory.** A schema's declared name and the
store's actual name can differ (an ORM may pluralise, a project may declare one thing and use
another). Some stores create a collection/table silently on first write, so a wrong name can
return zero rows with no error, and a write can leave a new empty one behind.

Use the `dbAccessor` reported by `zenify gate participants --json` for the repo in question — the
workspace's own read-only query tool for that repo, if configured. If none is configured, say so
rather than guessing at a query tool.

For a queue or Redis key, read the real name with `zenify redis-read` (SCAN/TYPE); where the
project exports queue metrics, check them first — `znf:_shared/evidence-sources`.

> ⚠️ **A read-only accessor is no barrier** if its connection can write. Never write directly —
> a write goes in a script you dry-run, then run via `zenify data run` (`_shared/data-scripts.md`).

## Output

### Usages found
| Repo | File:line | Role (reader/writer/publisher/subscriber/caller) | Notes |
|---|---|---|---|

### Assessment
- **Breaking?** yes/no — why (cite `file:line`)
- **Real-data check:** what the actual document/row/shape showed
- **Also needs changing:** files, if any
- **Deploy order:** subscriber before publisher for breaking pub/sub changes

### Domain-E2E backstop (when a journey covers it)

A static sweep proves the **shape** holds; it does NOT prove **behaviour** still works. If the
changed resource is a shared HTTP endpoint / collection covered by a journey (`.znf/e2e/` touches
that entity), **suggest running `zenify e2e run --repo <repo> --port <N>`** for the relevant
journey — its domain re-fetch is behavioural evidence grep cannot replace. **Advisory only**:
suggested when a journey already exists, never blocks the gate — `run` needs a dev-server +
Docker + creds, heavier than one inline pass. See `znf:e2e`.

---

## This is the default gate. When to escalate

`/gate` is what runs after every shared-resource edit: one inline pass, cheap, read-only,
safe to run unprompted. Use it by default and do not ask permission first.

Escalate to the global **`contract-sweep`** skill (hand-invoked, `disable-model-invocation: true`)
only when a single inline pass is not enough to trust the answer — too many usages to hold in
your head, several shared resources at once, or `/gate` came back clean but the change still
feels wrong. See `references/escalation-and-fanout.md` for the full criteria.

## References

- `references/escalation-and-fanout.md` — how the participant list is sourced, why the sweeps dispatch as agents, and the full criteria for escalating to `contract-sweep`.
