import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const source = readFileSync(new URL('./muse.js', import.meta.url), 'utf8')
const thread = 'https://muse.ai/thread/aaaaaaaa-1111-4000-8000-bbbbbbbbbbbb'

// Exercise the actual REPL script without a browser, real credentials or wall-clock sleeps.
function fakeAside({ mediaCount = 0, before = '', switchAt = Infinity, switchTo = thread.replace('aaaa', 'cccc'), running = false, stopUntil = 3000,
  resumeURL = '', continueURL, seen, answers, box = 1, checkOnly = false } = {}) {
  let now = 0, sent = ''
  const sideList = ['공폰 시청 중지 및 대기 공폰 시청 확인 중지하고 대기 오전 12:55', '폰 사용 시 멈춤 규칙 설정 폰 사용 시 멈추고 확인하는 규칙 설정 완료 오전 12:51']
  let url = 'https://muse.ai/'
  const events = []
  const tab = {
    url: () => url,
    waitForEvent(name) {
      assert.equal(name, 'download')
      return Promise.resolve({ path: () => '/test/saved' })
    },
    getByRole(role, { name, exact } = {}) {
      if (role === 'dialog') return {
        getByRole: (_, { name }) => ({ click: () => events.push(name) })
      }
      if (role === 'menuitem' && name === '저장') return { click: () => events.push(name) }
      if (role === 'log' && name === '채팅 메시지') return {
        count: () => 1,
        innerText: () => before + sent,
        locator: selector => {
          if (selector.includes('data-hatch-thread-media')) return {
            count: () => mediaCount, nth: index => ({ click: () => events.push(index) })
          }
          assert.match(selector, /\.prose/)
          return { allInnerTexts: () => answers || [now < 3500 ? '받았' : '받았음'] }
        },
      }
      if (role === 'button' && name === '새로운 사이드 채팅') return {
        click: () => { url = 'https://muse.ai/thread/new' },
      }
      // Conversation titles in Muse's side list are buttons too; real ones
      // (12-19) contained 중지 and 멈추 and are always on screen.
      if (role === 'button' && typeof name?.test === 'function') return {
        count: () => sideList.filter(label => name.test(label)).length + (name.test('중지') && (running || now < stopUntil) ? 1 : 0),
      }
      if (role === 'textbox' && name === '메시지 보내기' && exact) return {
        waitFor() {},
        count: () => box,
        fill: value => events.push(value),
        press: key => { events.push(key); url = thread; sent = '\n사용자 메시지' },
      }
      assert.fail('unexpected locator')
    },
  }
  const run = () => runInNewContext('(async () => {\n' + source + '\n})()', {
    Buffer, resumeURL, continueURL, seen, checkOnly,
    fs: { readFile: path => { assert.equal(path, '/test/saved'); return Buffer.from('photo') } },
    Date: { now: () => now },
    sleep(ms) {
      now += ms
      if (now >= switchAt) url = switchTo
    },
    secret: key => 'opaque-' + key,
    openTab: input => { url = input; return tab },
    closeTab: t => { assert.equal(t, tab); events.push('closed') },
    console: { log(line) {
      assert.match(line, /^MUSE:/)
      events.push([now, JSON.parse(Buffer.from(line.slice(5), 'base64'))])
    } },
  })
  return { run, events }
}

test('Muse waits for generation to stop and the answer to stabilize', async () => {
  const { run, events } = fakeAside({ resumeURL: thread })
  await run()
  assert.deepEqual(events, [[5000, { URL: thread, Text: '받았음' }], 'closed'])
})

test('Muse does not type into an existing conversation', async () => {
  const { run, events } = fakeAside({ before: 'another conversation' })
  await assert.rejects(run(), /empty new thread/)
  assert.deepEqual(events, ['closed'])
})

test('Muse refuses a reply if the tab changes thread', async () => {
  const { run, events } = fakeAside({ switchAt: 2000, resumeURL: thread })
  await assert.rejects(run(), /Unexpected thread/)
  assert.deepEqual(events, ['closed'])
})

test('send acknowledges the new thread before Muse answers', async () => {
  const { run, events } = fakeAside({ running: true })
  await run()
  assert.equal(events[2][1].Pending, true)
  assert.equal(events[2][1].Text, undefined)
  assert.ok(events[2][0] < 2000)
  assert.deepEqual(events.slice(0, 2), ['opaque-message', 'Enter'])
  assert.equal(events[2][1].URL, thread)
  assert.equal(events[3], 'closed')
})

test('resuming a thread only reads it and waits for loading and generation', async () => {
  const { run, events } = fakeAside({ resumeURL: thread })
  await run()
  assert.equal(events.length, 2)
  assert.deepEqual(events[0][1], { URL: thread, Text: '받았음' })
  assert.equal(events[1], 'closed')
})

test('resuming an active thread still reports pending', async () => {
  const { run, events } = fakeAside({ resumeURL: thread, running: true })
  await run()
  assert.equal(events.length, 2)
  assert.equal(events[0][1].Pending, true)
  assert.equal(events[1], 'closed')
})

test('Muse saves at most four media files on a finished thread', async () => {
  const { run, events } = fakeAside({ resumeURL: thread, mediaCount: 5 })
  await run()
  assert.equal(events.filter(x => x === '저장').length, 4)
  const result = events.at(-2)[1]
  assert.deepEqual(result.Files, Array(4).fill(Buffer.from('photo').toString('base64')))
  assert.equal(result.MediaError, true)
  assert.equal(events.at(-1), 'closed')
})

const saved = { continueURL: thread, before: '사용자 메시지: 첫 글\n이전 답', answers: ['진행 중', '이전 답'], stopUntil: 0 }

test('continue types into the saved thread once it has loaded and is idle', async () => {
  const { run, events } = fakeAside({ ...saved, mediaCount: 1 })
  await run()
  assert.deepEqual(events.slice(0, 2), ['opaque-message', 'Enter'])
  assert.deepEqual(events[2][1], { URL: thread, Pending: true, Text: '이전 답', Answers: 2, Media: 1 })
  assert.ok(events[2][0] >= 3000)
  assert.equal(events[3], 'closed')
})

test('continue never types when the saved thread is gone, replaced or busy', async () => {
  for (const [options, code] of [
    [{ before: '', switchAt: 2000, switchTo: 'https://muse.ai/' }, 'thread_unavailable'],
    [{ switchAt: 2000, switchTo: 'https://muse.ai/' }, 'thread_unavailable'],
    [{ before: '' }, 'thread_unavailable'],
    [{ switchAt: 2000 }, 'thread_mismatch'],
    [{ running: true }, 'busy'],
    [{ box: 0 }, 'busy'],
  ]) {
    const { run, events } = fakeAside({ ...saved, ...options })
    await run()
    assert.deepEqual(events.map(x => Array.isArray(x) ? x[1] : x), [{ Error: code }, 'closed'], code)
  }
})

test('a continued thread reports only answers and media newer than the delivery', async () => {
  const old = fakeAside({ resumeURL: thread, seen: { Answers: 2, Media: 2 }, answers: ['a', 'b'], mediaCount: 2, stopUntil: 0 })
  await old.run()
  assert.equal(old.events[0][1].Pending, true)
  assert.equal(old.events[0][1].Text, undefined)
  const fresh = fakeAside({ resumeURL: thread, seen: { Answers: 2, Media: 2 }, answers: ['a', 'b', 'c'], mediaCount: 3, stopUntil: 0 })
  await fresh.run()
  const result = fresh.events.at(-2)[1]
  assert.equal(result.Text, 'c')
  assert.equal(result.Files.length, 1)
  assert.ok(fresh.events.includes(2) && !fresh.events.includes(0))
})

test('expiry inspection waits for a stable reply without downloading attachments', async () => {
  const { run, events } = fakeAside({ resumeURL: thread, mediaCount: 5, checkOnly: true })
  await run()
  assert.deepEqual(events, [[5000, { URL: thread, Text: '받았음' }], 'closed'])
  const busy = fakeAside({ resumeURL: thread, running: true, checkOnly: true })
  await busy.run()
  assert.equal(busy.events[0][1].Pending, true)
  assert.equal(busy.events[1], 'closed')
})

test('a delivery followed by another in the same thread reports only its own answer', async () => {
  const bounded = fakeAside({ resumeURL: thread, seen: { Answers: 2, Media: 2, Until: 3, MediaUntil: 2, Bounded: true }, answers: ['a', 'b', 'c', 'd'], mediaCount: 3, stopUntil: 0 })
  await bounded.run()
  const result = bounded.events.at(-2)[1]
  assert.equal(result.Text, 'c')
  assert.equal(result.Files, undefined)
})
