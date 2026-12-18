// One Aside REPL per delivery. Never borrow a tab or resume an old thread.
const tab = await openTab('https://muse.ai/', { waitUntil: 'domcontentloaded' })
try {
  const newThread = 'https://muse.ai/thread/new'
  const log = tab.getByRole('log', { name: '채팅 메시지' })
  const box = tab.getByRole('textbox', { name: '메시지 보내기', exact: true })
  await tab.getByRole('button', { name: '새로운 사이드 채팅' }).click()
  await box.waitFor({ timeout: 10000 })
  if ((await log.innerText()).trim() || tab.url() !== newThread) {
    throw Error('Expected an empty new thread')
  }
  await box.fill(secret('message'))
  if (tab.url() !== newThread) throw Error('Thread changed before send')
  await box.press('Enter')

  const deadline = Date.now() + 90000
  const stop = tab.getByRole('button', { name: /중지|멈추|중단/ })
  let thread, previous, stableSince
  while (Date.now() < deadline) {
    await sleep(500)
    const url = tab.url()
    if (!thread && url === newThread) continue
    if (!/^https:\/\/muse\.ai\/thread\/[a-f0-9-]{36}$/.test(url) || (thread && thread !== url)) {
      throw Error('Unexpected thread')
    }
    thread = url
    // Only read rendered assistant prose. The log also contains the owner's
    // prompt, timestamps and controls, even while the answer is still empty.
    const text = (await log.locator('.hatch-chat-groupable-bubble .prose').allInnerTexts()).join('\n').trim()
    if (!text || await stop.count()) {
      previous = undefined
    } else if (text !== previous) {
      previous = text
      stableSince = Date.now()
    } else if (Date.now() - stableSince >= 1500) {
      if (tab.url() !== thread) throw Error('Thread changed during read')
      console.log('MUSE:' + Buffer.from(JSON.stringify({ URL: thread, Text: text })).toString('base64'))
      break
    }
  }
} finally {
  try { await closeTab(tab) } catch { await tab.evaluate(() => window.close()) }
}
