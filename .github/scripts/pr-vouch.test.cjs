const test = require('node:test')
const assert = require('node:assert/strict')
const triage = require('./pr-vouch.cjs')

function fixture(status, overrides = {}) {
  const writes = []
  const pr = {
    number: 334, state: 'open', user: { id: 11 }, base: { ref: 'main' },
    head: { repo: { id: 12 } }, body: 'Fixes #332', labels: [], ...overrides
  }
  const other = { number: 333, body: 'Closes #332.' }
  const github = {
    paginate: async (method, options) => {
      assert.equal(options.state, 'open')
      assert.equal(options.base, 'main')
      return [pr, other]
    },
    rest: {
      pulls: {
        get: async () => ({ data: pr }), list() {},
        update: async ({ pull_number, state }) => writes.push([state, pull_number])
      },
      issues: {
        addLabels: async ({ issue_number, labels }) => writes.push(['add', issue_number, ...labels]),
        removeLabel: async ({ issue_number, name }) => writes.push(['remove', issue_number, name])
      }
    }
  }
  const context = {
    repo: { owner: 'owner', repo: 'repo' },
    payload: { repository: { id: 10 }, pull_request: { number: 334, user: { id: 11 } } }
  }
  return { run: () => triage({ github, context, status }), github, other, writes }
}

test('overlapping issue flags the later PR and keeps it open', async () => {
  const f = fixture('unknown')
  await f.run()
  assert.deepEqual(f.writes, [['add', 334, 'vouch:unvouched', 'possible-duplicate']])
})

test('only an explicit denouncement closes the current fork PR', async () => {
  const f = fixture('denounced')
  await f.run()
  assert.deepEqual(f.writes, [['closed', 334], ['add', 334, 'vouch:denounced']])
})

test('vouch and write access update only managed labels', async () => {
  for (const status of ['vouched', 'collaborator']) {
    const f = fixture(status, {
      labels: ['vouch:unvouched', 'possible-duplicate', 'bug'].map(name => ({ name })),
      body: 'Refs #332'
    })
    await f.run()
    assert.deepEqual(f.writes, [
      ['remove', 334, 'vouch:unvouched'], ['remove', 334, 'possible-duplicate'],
      ['add', 334, 'vouch:trusted']
    ])
  }
})

test('no action on closed, changed author or same-repository PRs', async () => {
  for (const fields of [{ state: 'closed' }, { user: { id: 13 } }, { head: { repo: { id: 10 } } }]) {
    const f = fixture('denounced', fields)
    await f.run()
    assert.deepEqual(f.writes, [])
  }
})

test('unrecognized output fails before any mutation', async () => {
  const f = fixture('unexpected')
  await assert.rejects(f.run(), /status/)
  assert.deepEqual(f.writes, [])
})

test('ignore newer PRs, mere mentions and other repositories', async () => {
  for (const other of [{ number: 335 }, { body: 'See #332' }, { body: 'Fixes org/project#332' }]) {
    const f = fixture('unknown', { labels: [{ name: 'vouch:unvouched' }] })
    Object.assign(f.other, other)
    await f.run()
    assert.deepEqual(f.writes, [])
  }
})

test('a bot name alone grants no trust or CI approval', async () => {
  const f = fixture('bot', { body: null })
  await f.run()
  assert.deepEqual(f.writes, [['add', 334, 'vouch:unvouched']])
})

test('qualified local references match shorthand, but foreign links never do', async () => {
  for (const ref of ['OWNER/Repo#332', 'https://github.com/Owner/repo/issues/332']) {
    const f = fixture('unknown', { body: 'Resolves ' + ref })
    await f.run()
    assert.deepEqual(f.writes, [['add', 334, 'vouch:unvouched', 'possible-duplicate']])
  }
  const f = fixture('unknown', { body: 'Fixes https://github.com/other/repo/issues/332' })
  await f.run()
  assert.deepEqual(f.writes, [['add', 334, 'vouch:unvouched']])
})

test('a label failure cannot prevent an explicit block', async () => {
  const f = fixture('denounced', { labels: [{ name: 'vouch:unvouched' }] })
  f.github.rest.issues.removeLabel = async () => { throw new Error('label error') }
  await assert.rejects(f.run(), /label error/)
  assert.deepEqual(f.writes, [['closed', 334]])
})
