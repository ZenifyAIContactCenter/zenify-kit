import { expect, mock, test } from 'claude-code/testing'
import { formatContext, isRepoRead, parseSkill, reposTouched } from './repo-context'

const WS = '/w'
const CWD = '/w'
const MARKER = '/w/.zenify/manifest.json'
const SESSION = 'aaaaaaaa-1111-2222-3333-444444444444'

type World = {
  // path -> text for fs.read
  files?: Record<string, string>
  // `<ref>:<path>` -> text for git show; `<ref> tree` -> ls-tree output
  git?: Record<string, string>
  // repos present as directories
  repos?: string[]
  gitThrows?: boolean
  gitCalls?: string[][]
  symlinks?: string[]
}

const SKILL = (name: string, desc: string) => `---\nname: ${name}\ndescription: ${desc}\n---\nbody`

function engine(on: any, world: World) {
  on('command.register', (_: unknown, e: { name: string }) => ({ value: { command: e.name } }))
  on('session.start', (_: unknown, e: { cwd: string }) => ({ cwd: e.cwd }))
  on('session.cwd', () => ({ value: CWD }))
  on('session.id', () => ({ value: SESSION }))
  on('tool.call', () => ({ result: {} }))
  on('tool.check', () => ({ decision: 'allow' }))
  on('turn.complete', (_: unknown, e: { answer: string }) => ({ text: e.answer }))
  on('classic.PermissionRequest', () => ({}))
  on('classic.SubagentStart', () => ({}))
  on('classic.SubagentStop', () => ({}))
  on('config.set', (_: unknown, e: { value: unknown }) => ({ value: e.value }))
  on('fs.write', () => ({ value: undefined }))
  on('ui.open', () => ({ value: { isPlaced: true } }))
  on('ui.close', () => ({ value: undefined }))
  on('ui.panes', () => ({ value: [] }))
  on('ui.status', () => ({ value: undefined }))
  on('ui.toast', () => ({ value: undefined }))
  on('fs.stat', (_: unknown, e: { path: string }) => {
    if (e.path === MARKER || (world.repos ?? []).some(r => e.path === `${WS}/repos/${r}`)) return { value: { kind: 'file', size: 1, mtimeMs: 1, isLink: false } }
    if (world.files?.[e.path] !== undefined) return { value: { kind: 'file', size: 1, mtimeMs: 1, isLink: (world.symlinks ?? []).includes(e.path) } }
    return { deny: `ENOENT: no such file, stat '${e.path}'` }
  })
  on('fs.read', (_: unknown, e: { path: string }) => {
    const text = world.files?.[e.path]
    return text === undefined ? { deny: `ENOENT: no such file, open '${e.path}'` } : { value: text }
  })
  on('process.run', (_: unknown, e: { argv: string[] }) => {
    if (e.argv[0] === 'git') {
      world.gitCalls?.push([...e.argv])
      if (world.gitThrows) return { deny: 'spawn git ENOENT' }
      const args = e.argv.slice(3)
      const key = args[0] === 'show' ? args[1] : args[0] === 'ls-tree' ? `${args[3]} tree` : ''
      const text = world.git?.[key]
      return { value: text === undefined ? { exitCode: 128, stdout: '', stderr: 'fatal' } : { exitCode: 0, stdout: text, stderr: '' } }
    }
    if (e.argv.join(' ') === 'zenify feature') return { value: { exitCode: 0, stdout: 'github.issues off\ntrack off\ntrack.feedback off\ninfra off\n', stderr: '' } }
    if (e.argv.join(' ') === 'zenify reviewer get') return { value: { exitCode: 0, stdout: 'agent+project\n', stderr: '' } }
    return { value: { exitCode: 0, stdout: JSON.stringify({ enabled: false, rules: null, running: null, today: {}, backlog: {} }), stderr: '' } }
  })
}

async function start($: any, clock: { settle: () => Promise<void> }) {
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  await clock.settle()
}

const lumi = (): World => ({
  repos: ['lumi'],
  files: { '/w/repos/lumi/.claude/worktree.json': '{"baseRef":"origin/staging"}', '/w/repos/lumi/CLAUDE.md': 'WORKING TREE MD' },
  git: {
    'origin/staging:CLAUDE.md': '# lumi rules\nrouting table',
    'origin/staging tree': '.claude/skills/chat-node/SKILL.md\n.claude/skills/speckit-plan/SKILL.md\n.claude/skills/chat-node/notes.md\n',
    'origin/staging:.claude/skills/chat-node/SKILL.md': SKILL('chat-node', 'Prompt config for chat nodes'),
    'origin/staging:.claude/skills/speckit-plan/SKILL.md': SKILL('speckit-plan', 'legacy'),
  },
  gitCalls: [],
})

const ctxOf = (r: any): string[] => (r as any).context ?? []

test('reposTouched finds repos in every form', () => {
  expect(reposTouched({ tool: 'Bash', command: 'git -C repos/lumi show origin/staging:app/main.py' })).toEqual(['lumi'])
  expect(reposTouched({ tool: 'Bash', command: 'cd repos/be && ls' })).toEqual(['be'])
  expect(reposTouched({ tool: 'Bash', command: 'git show origin/main:repos/web/src/a.ts' })).toEqual(['web'])
  expect(reposTouched({ tool: 'Read', file_path: '/w/repos/lumi/.worktrees/slug/app/main.py' })).toEqual(['lumi'])
  expect(reposTouched({ tool: 'Grep', path: 'repos/hub', pattern: 'x' })).toEqual(['hub'])
  expect(reposTouched({ tool: 'Glob', pattern: 'repos/chatting/**/*.js' })).toEqual(['chatting'])
  expect(reposTouched({ tool: 'Bash', command: 'git -C repos/a log && git -C repos/b log' })).toEqual(['a', 'b'])
  expect(reposTouched({ tool: 'Bash', command: 'ls myrepos/x docs/repos-notes' })).toEqual([])
  expect(reposTouched({ tool: 'Bash', command: 'ls', tool_use_id: 'repos/zzz' })).toEqual([])
  // content of a Write/Edit or an Agent prompt is not a touch
  expect(reposTouched({ tool: 'Write', file_path: '/w/docs/a.md', content: 'see repos/lumi' })).toEqual([])
  expect(reposTouched({ tool: 'Agent', prompt: 'look at repos/lumi' })).toEqual([])
  expect(reposTouched({ tool: 'Bash', command: 'ls repos/lumi.' })).toEqual(['lumi'])
})

test('isRepoRead is true only for a Read inside that repo', () => {
  expect(isRepoRead({ tool: 'Read', file_path: '/w/repos/lumi/app/main.py' }, 'lumi')).toBe(true)
  expect(isRepoRead({ tool: 'Read', file_path: '/w/repos/lumi2/app/main.py' }, 'lumi')).toBe(false)
  expect(isRepoRead({ tool: 'Bash' }, 'lumi')).toBe(false)
  // a Read under .claude/ registers no skills, so it is not a natural load
  expect(isRepoRead({ tool: 'Read', file_path: '/w/repos/lumi/.claude/skills/x/SKILL.md' }, 'lumi')).toBe(false)
})

test('parseSkill reads single-line and folded descriptions', () => {
  expect(parseSkill('---\nname: a\ndescription: one line\n---\nx', 'p')).toEqual({ name: 'a', description: 'one line', path: 'p' })
  expect(parseSkill('---\nname: b\ndescription: >\n  folded\n  text\nother: 1\n---\n', 'p')?.description).toBe('folded text')
  expect(parseSkill('---\nname: c\ndescription: plain\n  continued\n---\n', 'p')?.description).toBe('plain continued')
  expect(parseSkill('no front matter', 'p')).toBeUndefined()
})

test('formatContext truncates a huge CLAUDE.md and says where to read the rest', () => {
  const text = formatContext('x', 'origin/main', 'a'.repeat(20000), [])
  expect(text.length).toBeLessThan(13000)
  expect(text).toContain('truncated')
})

test('first touch injects CLAUDE.md and skills at baseRef; the second touch does not', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const first: any = await $.tool.call({ tool: 'Bash', command: 'git -C repos/lumi show origin/staging:app/main.py' } as any)
  const ctx = ctxOf(first)
  expect(ctx).toHaveLength(1)
  expect(ctx[0]).toContain('# lumi rules')
  expect(ctx[0]).toContain('at origin/staging')
  expect(ctx[0]).not.toContain('WORKING TREE MD')
  expect(ctx[0]).toContain('- chat-node: Prompt config for chat nodes (repos/lumi/.claude/skills/chat-node/SKILL.md)')
  expect(ctx[0]).not.toContain('speckit')
  expect(ctx[0]).toContain('Read the SKILL.md')
  const second: any = await $.tool.call({ tool: 'Bash', command: 'git -C repos/lumi grep foo origin/staging' } as any)
  expect(ctxOf(second)).toHaveLength(0)
})

test('a subagent gets its own injection per repo, and the main agent keeps its own', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'cd repos/lumi && ls' } as any))).toHaveLength(1)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'cd repos/lumi && ls', agentId: 'a-1' } as any))).toHaveLength(1)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'cd repos/lumi && ls', agentId: 'a-1' } as any))).toHaveLength(0)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'cd repos/lumi && ls', agentId: 'a-2' } as any))).toHaveLength(1)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'cd repos/lumi && ls' } as any))).toHaveLength(0)
})

test('a worktree path maps to its repo', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const r: any = await $.tool.call({ tool: 'Grep', path: '/w/repos/lumi/.worktrees/my-slug/app', pattern: 'x' } as any)
  expect(ctxOf(r)[0]).toContain('# lumi rules')
})

test('a main-loop Read inside the repo adds nothing (the harness loads it) but is counted as seen', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  expect(ctxOf(await $.tool.call({ tool: 'Read', file_path: '/w/repos/lumi/app/main.py' } as any))).toHaveLength(0)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'git -C repos/lumi log' } as any))).toHaveLength(0)
})

test('a path that is not a checkout in this workspace adds nothing', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'ls repos/ghost' } as any))).toHaveLength(0)
})

test('an unfetched baseRef falls back to HEAD then the working tree CLAUDE.md', async ($, on) => {
  const world = lumi()
  world.git = {}
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const r: any = await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any)
  expect(ctxOf(r)[0]).toContain('WORKING TREE MD')
  expect(ctxOf(r)[0]).toContain('from the working tree')
})

test('fail open: git cannot start, the tool call still returns its result and no context', async ($, on) => {
  const world = lumi()
  world.gitThrows = true
  world.files = {}
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const r: any = await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any)
  expect(ctxOf(r)).toHaveLength(0)
  expect(r.deny).toBeUndefined()
})

test('a new session.start (compact, clear) injects again', async ($, on) => {
  const world = lumi()
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any))).toHaveLength(1)
  await start($, clock)
  expect(ctxOf(await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any))).toHaveLength(1)
})

test('a CLAUDE.md symlink in the working tree is never read; a leading-dash baseRef is ignored', async ($, on) => {
  const world = lumi()
  world.git = {}
  world.files = { '/w/repos/lumi/.claude/worktree.json': '{"baseRef":"-Ofoo"}', '/w/repos/lumi/CLAUDE.md': 'SECRET VIA SYMLINK' }
  world.symlinks = ['/w/repos/lumi/CLAUDE.md']
  world.gitCalls = []
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const r: any = await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any)
  expect(ctxOf(r)).toHaveLength(0)
  expect(world.gitCalls!.some(a => a.some(x => x.startsWith('-Ofoo')))).toBe(false)
})

test('at most 30 skills are fetched and the rest is counted', async ($, on) => {
  const world = lumi()
  const names = Array.from({ length: 40 }, (_, i) => `s${i}`)
  world.git = { 'origin/staging:CLAUDE.md': 'md', 'origin/staging tree': names.map(n => `.claude/skills/${n}/SKILL.md\n`).join('') }
  for (const n of names) world.git[`origin/staging:.claude/skills/${n}/SKILL.md`] = SKILL(n, 'd')
  world.gitCalls = []
  engine(on, world)
  const clock = mock.clock(on)
  await start($, clock)
  const r: any = await $.tool.call({ tool: 'Bash', command: 'ls repos/lumi' } as any)
  expect(ctxOf(r)[0]).toContain('… 10 more')
  expect(world.gitCalls!.filter(a => a[3] === 'show' && a[4].includes('SKILL.md'))).toHaveLength(30)
})
