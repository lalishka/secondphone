// The Go adapter supplies resumeURL only from the owner's saved thread index.
// Always use our own tab. A resumed chat never receives keyboard input.
const resume = typeof resumeURL === 'string' ? resumeURL : ''
const tab = await openTab(resume || 'https://muse.ai/', { waitUntil: 'domcontentloaded' })
try {
  const newThread = 'https://muse.ai/thread/new'
  const log = tab.getByRole('log', { name: '채팅 메시지' })
  if (!resume) {
    const box = tab.getByRole('textbox', { name: '메시지 보내기', exact: true })
    await tab.getByRole('button', { name: '새로운 사이드 채팅' }).click()
    await box.waitFor({ timeout: 10000 })
    if ((await log.innerText()).trim() || tab.url() !== newThread) {
      throw Error('Expected an empty new thread')
    }
    await box.fill(secret('message'))
    if (tab.url() !== newThread) throw Error('Thread changed before send')
    await box.press('Enter')
  }

  const start = Date.now()
  const stop = tab.getByRole('button', { name: /중지|멈추|중단/ })
  let thread = resume, previous, stableSince, result, partial
  while (Date.now() - start < (resume ? 8000 : 15000)) {
    await sleep(500)
    const url = tab.url()
    if (!thread && url === newThread) continue
    if (!/^https:\/\/muse\.ai\/thread\/[a-f0-9-]{36}$/.test(url) || (thread && thread !== url)) {
      throw Error('Unexpected thread')
    }
    thread = url
    // A send acknowledges only the new thread. Never wait for generation
    // here or implicitly resend a request whose outcome is uncertain.
    if (!resume) break
    // Ignore the prompt, timestamps and progress messages above the last answer.
    const answers = await log.locator('.hatch-chat-groupable-bubble .prose').allInnerTexts()
    const text = answers.at(-1)?.trim()
    if (!text || await stop.count()) {
      if (text) partial = text
      previous = undefined
    } else if (text !== previous) {
      previous = text
      stableSince = Date.now()
    } else if (Date.now() - stableSince >= 1500 && Date.now() - start >= 4000) {
      result = { URL: thread, Text: text }
      break
    }
  }
  if (!thread || tab.url() !== thread) throw Error('Thread unavailable')
  // Muse can continue server-side for minutes after our REPL exits.
  console.log('MUSE:' + Buffer.from(JSON.stringify(result || { URL: thread, Pending: true, Text: partial })).toString('base64'))
} finally {
  try { await closeTab(tab) } catch { await tab.evaluate(() => window.close()) }
}
