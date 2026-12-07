import { expect, mock, test } from 'claude-code/testing'
import { trackPaneOf } from './config'

const CWD = '/w/app'
const WS_MARKER = '/w/.zenify/manifest.json'
const SESSION = 'aaaaaaaa-1111-2222-3333-444444444444'
// FR-17.2/17.3: the only argv the config rows may run (stats runs are the track pane's).
const ALLOWED = [
  'zenify feature',
  'zenify feature track on',
  'zenify feature track off',
  'zenify feature github.issues on',
  'zenify feature github.issues off',
  'zenify feature track.feedback on',
  'zenify feature track.feedback off',
  'zenify reviewer get',
  'zenify reviewer set agent',
  'zenify reviewer set codex',
  'zenify reviewer set project',
  'zenify reviewer set agent+project',
]

type Run = { exitCode: number; stdout: string; stderr: string }
const ok = (stdout: string): Run => ({ exitCode: 0, stdout, stderr: '' })
const fail = (stderr: string): Run => ({ exitCode: 1, stdout: '', stderr })

const STATS = JSON.stringify({
  enabled: true,
  malformed: 0,
  scale: { source: 'default', n: 0, S: 30, M: 90, L: 240 },
  rules: [],
  today: { date: '2026-11-02', plans: {}, started: {}, ended: {}, tasks: 0, rounds: 0, prsOpened: 0, merged: 0, mergedError: '', items: [], dailyPlan: null, prOpen: [], prStatusError: '' },
  running: [],
  estimate: { byKind: {}, hotfix: { n: 0, medianMin: null, p90Min: null }, phaseShare: {} },
  quality: { byKind: {}, fix: { n: 0, roundAvg: null, wideRate: null, regressionRate: null } },
  backlog: { items: [], ghError: '' },
  onboarded: true,
})

type World = {
  // Answers by the joined argv; a missing entry exits 127.
  runs: Record<string, Run>
  // Holds the answer to this joined argv until the promise resolves (a read in flight).
  holdRun?: Record<string, Promise<void>>
  // Holds the writer for the first set of this key until the promise resolves (an align in flight).
  holdSet?: Record<string, Promise<void>>
  // Joined argv that cannot start (the call rejects with this reason).
  rejects?: Record<string, string>
  // No `.zenify/manifest.json` at or above the cwd.
  noWorkspace?: boolean
}

// `rows`: each row's value as the writer last stored it.
type Calls = { run: string[]; set: { key: string; value: unknown }[]; toast: string[]; rows: Record<string, unknown> }

// Every hook here stands for the engine beneath the plugin.
function engine(on: any, world: World): Calls {
  const calls: Calls = { run: [], set: [], toast: [], rows: {} }
  on('command.register', (_: unknown, e: { name: string }) => ({ value: { command: e.name } }))
  on('session.start', (_: unknown, e: { cwd: string }) => ({ cwd: e.cwd }))
  on('session.cwd', () => ({ value: CWD }))
  on('session.id', () => ({ value: SESSION }))
  on('ui.status', () => ({ value: undefined }))
  on('ui.toast', (_: unknown, e: { text: string }) => {
    calls.toast.push(e.text)
    return { value: undefined }
  })
  on('fs.stat', (_: unknown, e: { path: string }) =>
    e.path === WS_MARKER && !world.noWorkspace ? { value: { kind: 'file', size: 1, mtimeMs: 1, isLink: false } } : { deny: `ENOENT: no such file, stat '${e.path}'` },
  )
  on('fs.read', (_: unknown, e: { path: string }) => ({ deny: `ENOENT: no such file, open '${e.path}'` }))
  // The writer beneath every config.set hook: the row takes the value.
  on('config.set', async (_: unknown, e: { key: string; value: unknown }) => {
    calls.set.push({ key: e.key, value: e.value })
    const hold = world.holdSet?.[e.key]
    if (hold) {
      delete world.holdSet![e.key]
      await hold
    }
    calls.rows[e.key] = e.value
    return { value: e.value }
  })
  on('config.describe', (_: unknown, e: { label: string; isHidden: boolean }) => ({ label: e.label, isHidden: e.isHidden }))
  on('process.run', async (_: unknown, e: { argv: string[] }) => {
    if (e.argv[1] === 'track') return { value: ok(STATS) }
    const key = e.argv.join(' ')
    calls.run.push(key)
    if (world.holdRun?.[key]) await world.holdRun[key]
    if (world.rejects?.[key]) return { deny: world.rejects[key] }
    return { value: world.runs[key] ?? { exitCode: 127, stdout: '', stderr: `unexpected ${key}` } }
  })
  return calls
}

// The rows as the defaults hold them, matching the sources below unless a test says otherwise.
const SYNCED = { 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback off\ninfra off\n'), 'zenify reviewer get': ok('agent+project\n') }

async function start($: any, clock: { settle: () => Promise<void> }) {
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  await clock.settle()
}

test('SC-41: setting znf.track to true runs `zenify feature track on` and the set goes on', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature track on': ok('track on\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  const res = await $.config.set({ key: 'znf.track', value: true })
  expect(calls.run).toEqual(['zenify feature track on'])
  expect(res).toEqual({ value: true })
  expect(calls.set).toEqual([{ key: 'znf.track', value: true }])
})

test('SC-41: a failing `zenify feature track on` denies the set with its stderr', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature track on': fail('overlay: permission denied\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  const res = await $.config.set({ key: 'znf.track', value: true })
  expect(res).toEqual({ deny: 'overlay: permission denied' })
  expect(calls.set).toEqual([])
})

test('FR-17.2: znf.githubIssues false runs `zenify feature github.issues off`', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature github.issues off': ok('github.issues off\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.githubIssues', value: false })).toEqual({ value: false })
  expect(calls.run).toEqual(['zenify feature github.issues off'])
})

test('FR-17.2: znf.reviewer codex runs `zenify reviewer set codex`; a command that cannot start denies', async ($, on) => {
  const calls = engine(on, {
    runs: { ...SYNCED, 'zenify reviewer set codex': ok('ZNF_REVIEWER=codex\n') },
    rejects: { 'zenify reviewer set agent': 'spawn zenify ENOENT' },
  })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.reviewer', value: 'codex' })).toEqual({ value: 'codex' })
  const denied = (await $.config.set({ key: 'znf.reviewer', value: 'agent' })) as { deny?: string }
  expect(denied.deny).toContain('spawn zenify ENOENT')
  expect(calls.run).toEqual(['zenify reviewer set codex', 'zenify reviewer set agent'])
})

test('FR-17.4: znf.trackPane runs no command', async ($, on) => {
  const calls = engine(on, { runs: SYNCED })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.trackPane', value: 'command' })).toEqual({ value: 'command' })
  expect(calls.run).toEqual([])
})

test('FR-11.8: znf.tips runs no command', async ($, on) => {
  const calls = engine(on, { runs: SYNCED })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.tips', value: false })).toEqual({ value: false })
  expect(calls.run).toEqual([])
})

test('SC-41: `zenify feature` says track on while the option is false: session start sets znf.track true', { options: { track: false } }, async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback off\ninfra off\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.toast).toEqual([])
  expect(calls.set).toEqual([{ key: 'znf.track', value: true }])
  expect(calls.run).toEqual(['zenify feature', 'zenify reviewer get'])
  for (const argv of calls.run) expect(ALLOWED).toContain(argv)
})

test('FR-17.3: rows in step with their sources are left alone', { options: { track: true, githubIssues: true, reviewer: 'codex' } }, async ($, on) => {
  const calls = engine(on, { runs: { 'zenify feature': ok('github.issues on\ntrack on\ntrack.feedback off\ninfra off\n'), 'zenify reviewer get': ok('codex\n') } })
  const clock = mock.clock(on)
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  await clock.settle()
  expect(calls.run).toEqual(['zenify feature', 'zenify reviewer get'])
  expect(calls.set).toEqual([])
})

test('FR-4.11.1: a reviewer source of project sets znf.reviewer project without throwing', { options: { reviewer: 'agent' } }, async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify reviewer get': ok('project\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.set).toEqual([{ key: 'znf.reviewer', value: 'project' }])
})

test('FR-4.11.6: a reviewer source of agent+project sets znf.reviewer agent+project without throwing', { options: { reviewer: 'agent' } }, async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify reviewer get': ok('agent+project\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.set).toEqual([{ key: 'znf.reviewer', value: 'agent+project' }])
})

test('FR-17.3: a reviewer source of codex sets znf.reviewer codex', { options: { reviewer: 'agent' } }, async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify reviewer get': ok('codex\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.set).toEqual([{ key: 'znf.reviewer', value: 'codex' }])
})

test('FR-17.3: a failing read is a ⚠ toast and no row changes', async ($, on) => {
  const calls = engine(on, { runs: { 'zenify feature': fail('overlay: bad yaml\n'), 'zenify reviewer get': ok('codex\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.toast.some(t => t.startsWith('⚠') && t.includes('overlay: bad yaml'))).toBe(true)
  expect(calls.set).toEqual([{ key: 'znf.reviewer', value: 'codex' }])
})

const deferred = () => {
  let release!: () => void
  const promise = new Promise<void>(r => (release = r))
  return { promise, release }
}
// A person's change in the /config menu.
const COMPOSER = { kind: 'composer' } as const

test('a person setting a row while the startup sync sets the same row still runs its command', { options: { track: false } }, async ($, on) => {
  const gate = deferred()
  const calls = engine(on, {
    runs: { ...SYNCED, 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback off\ninfra off\n'), 'zenify feature track off': ok('track off\n') },
    holdSet: { 'znf.track': gate.promise },
  })
  const clock = mock.clock(on)
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  // The sync's set of znf.track=true is held in the writer; the person turns it off meanwhile.
  while (!calls.set.length) await clock.settle()
  const res = await $.config.set({ key: 'znf.track', value: false, origin: COMPOSER } as any)
  gate.release()
  await clock.settle()
  expect(res).toEqual({ value: false })
  expect(calls.run).toContain('zenify feature track off')
})

test('the startup sync does not overwrite a row a person changed after its read', { options: { track: false } }, async ($, on) => {
  const gate = deferred()
  const calls = engine(on, {
    runs: { ...SYNCED, 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback off\ninfra off\n'), 'zenify feature track off': ok('track off\n') },
    holdRun: { 'zenify feature': gate.promise },
  })
  const clock = mock.clock(on)
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  while (!calls.run.includes('zenify feature')) await clock.settle()
  // The read saw `track on`; before it returns the person turns the row off.
  await $.config.set({ key: 'znf.track', value: false, origin: COMPOSER } as any)
  gate.release()
  await clock.settle()
  expect(calls.set).toEqual([{ key: 'znf.track', value: false }])
  expect(calls.toast).toEqual([])
})

test('a person change landing while the sync set of that row is in flight is the final value', { options: { track: false } }, async ($, on) => {
  const gate = deferred()
  const calls = engine(on, {
    runs: { ...SYNCED, 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback off\ninfra off\n'), 'zenify feature track off': ok('track off\n') },
    holdSet: { 'znf.track': gate.promise },
  })
  const clock = mock.clock(on)
  await $.session.start({ cwd: CWD, source: 'startup' } as any)
  // The sync's znf.track=true is held in the writer and stored after the person's false.
  while (!calls.set.length) await clock.settle()
  await $.config.set({ key: 'znf.track', value: false, origin: COMPOSER } as any)
  gate.release()
  await clock.settle()
  expect(calls.rows['znf.track']).toBe(false)
  expect(calls.run.filter(r => r.startsWith('zenify feature track'))).toEqual(['zenify feature track off'])
  expect(calls.toast).toEqual([])
})

const ROW = (key: string) => ({ key, label: key, isHidden: false, provider: { kind: 'plugin', name: 'znf' } }) as any
const KEYS = ['znf.track', 'znf.githubIssues', 'znf.trackFeedback', 'znf.infra', 'znf.trackPane', 'znf.tips', 'znf.reviewer']

test('SC-42: outside a workspace the znf rows are hidden, others stay, nothing runs and sets are denied', async ($, on) => {
  const calls = engine(on, { runs: SYNCED, noWorkspace: true })
  const clock = mock.clock(on)
  await start($, clock)
  for (const key of KEYS) expect((await $.config.describe(ROW(key))).isHidden).toBe(true)
  expect((await $.config.describe(ROW('theme'))).isHidden).toBe(false)
  expect(calls.run).toEqual([])
  const res = await $.config.set({ key: 'znf.track', value: true })
  expect(res).toEqual({ deny: 'znf settings are only available inside a zenify workspace' })
  expect(calls.run).toEqual([])
  expect(calls.set).toEqual([])
  expect(calls.toast).toEqual([])
})

test('SC-42: inside a workspace the znf rows show', async ($, on) => {
  engine(on, { runs: SYNCED })
  const clock = mock.clock(on)
  await start($, clock)
  for (const key of KEYS) expect((await $.config.describe(ROW(key))).isHidden).toBe(false)
})

test('SC-15: setting znf.trackFeedback to true runs `zenify feature track.feedback on`', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature track.feedback on': ok('track.feedback on\ninfra off\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.trackFeedback', value: true })).toEqual({ value: true })
  expect(calls.run).toEqual(['zenify feature track.feedback on'])
})

test('SC-15: `zenify feature` says track.feedback on: session start sets znf.trackFeedback true', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature': ok('github.issues off\ntrack on\ntrack.feedback on\ninfra off\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  expect(calls.toast).toEqual([])
  expect(calls.set).toContainEqual({ key: 'znf.trackFeedback', value: true })
})

test('FR-10.1: setting znf.infra to true runs `zenify feature infra on`', async ($, on) => {
  const calls = engine(on, { runs: { ...SYNCED, 'zenify feature infra on': ok('infra on\n') } })
  const clock = mock.clock(on)
  await start($, clock)
  calls.run.length = 0
  expect(await $.config.set({ key: 'znf.infra', value: true })).toEqual({ value: true })
  expect(calls.run).toEqual(['zenify feature infra on'])
})

test('SC-16: trackPaneOf defaults to off; an explicit auto or command is kept', () => {
  expect(trackPaneOf({})).toBe('off')
  expect(trackPaneOf({ trackPane: 'bogus' })).toBe('off')
  expect(trackPaneOf({ trackPane: 'auto' })).toBe('auto')
  expect(trackPaneOf({ trackPane: 'command' })).toBe('command')
})
