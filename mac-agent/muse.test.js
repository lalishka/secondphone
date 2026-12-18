import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const source = readFileSync(new URL('./muse.js', import.meta.url), 'utf8')
const thread = 'https://muse.ai/thread/aaaaaaaa-1111-4000-8000-bbbbbbbbbbbb'

// Exercise the actual REPL script without a browser, real credentials or wall-clock sleeps.
function fakeAside({ mediaCount = 0, before = '', switchAt = Infinity, running = false, resumeURL = '' } = {}) {
  let now = 0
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
        innerText: () => before,
        locator: selector => {
          if (selector.includes('data-hatch-thread-media')) return {
            count: () => mediaCount, nth: index => ({ click: () => events.push(index) })
          }
          assert.match(selector, /\.prose/)
          return { allInnerTexts: () => [now < 3500 ? '받았' : '받았음'] }
        },
      }
      if (role === 'button' && name === '새로운 사이드 채팅') return {
        click: () => { url = 'https://muse.ai/thread/new' },
      }
      if (role === 'button' && name.test('중지')) return { count: () => running || now < 3000 ? 1 : 0 }
      if (role === 'textbox' && name === '메시지 보내기' && exact) return {
        waitFor() {},
        fill: value => events.push(value),
        press: key => { events.push(key); url = thread },
      }
      assert.fail('unexpected locator')
    },
  }
  const run = () => runInNewContext('(async () => {\n' + source + '\n})()', {
    Buffer, resumeURL,
    fs: { readFile: path => { assert.equal(path, '/test/saved'); return Buffer.from('photo') } },
    Date: { now: () => now },
    sleep(ms) {
      now += ms
      if (now >= switchAt) url = thread.replace('aaaa', 'cccc')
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
