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
    const hasMedia = !text && await log.locator('[data-hatch-thread-media]').count()
    if ((!text && !hasMedia) || await stop.count()) {
      if (text) partial = text
      stableSince = undefined
      previous = undefined
    } else if (stableSince === undefined || text !== previous) {
      previous = text
      stableSince = Date.now()
    } else if (Date.now() - stableSince >= 1500 && Date.now() - start >= 4000) {
      result = { URL: thread, Text: text || 'Muse 첨부 파일' }
      break
    }
  }
  if (!thread || tab.url() !== thread) throw Error('Thread unavailable')
  // Use Muse's Save action for attachments in this conversation only. Never
  // follow a link in the model's text or use a filename provided by the site.
  if (result) {
    const media = log.locator('[data-hatch-thread-media][role="button"]:not(.ms-auto *)')
    const count = await media.count()
    let size = 0
    for (let i = 0; i < Math.min(count, 4); i++) {
      try {
        if (tab.url() !== thread) throw Error('Thread changed')
        await media.nth(i).click({ timeout: 5000 })
        const viewer = tab.getByRole('dialog')
        await viewer.getByRole('button', { name: '추가 옵션', exact: true }).click({ timeout: 5000 })
        const download = tab.waitForEvent('download', { timeout: 12000 })
        await tab.getByRole('menuitem', { name: '저장', exact: true }).click({ timeout: 4000 })
        const data = await fs.readFile(await (await download).path())
        size += data.length
        if (size > 32 * 1024 * 1024) throw Error('Attachment limit')
        result.Files ??= []
        result.Files.push(data.toString('base64'))
        if (i + 1 < count) await viewer.getByRole('button', { name: '닫기', exact: true }).click()
      } catch {
        result.MediaError = true
        break
      }
    }
    if (count > 4) result.MediaError = true
  }
  // Muse can continue server-side for minutes after our REPL exits.
  console.log('MUSE:' + Buffer.from(JSON.stringify(result || { URL: thread, Pending: true, Text: partial })).toString('base64'))
} finally {
  try { await closeTab(tab) } catch { await tab.evaluate(() => window.close()) }
}
