// The Go adapter supplies resumeURL, continueURL and seen only from the owner's
// saved index. Always use our own tab. A resumed chat never receives keyboard
// input. A continued chat receives it only after that exact thread has loaded.
const resume = typeof resumeURL === 'string' ? resumeURL : ''
const extend = typeof continueURL === 'string' ? continueURL : ''
const base = typeof seen === 'object' ? seen : { Answers: 0, Media: 0 }
// A later message in the same conversation bounds this delivery's answers.
const until = base.Bounded ? base.Until : undefined
const emit = value => console.log('MUSE:' + Buffer.from(JSON.stringify(value)).toString('base64'))
const threadPattern = /^https:\/\/muse\.ai\/thread\/[a-f0-9-]{36}$/
let tab
try {
  tab = await openTab(resume || extend || 'https://muse.ai/', { waitUntil: 'domcontentloaded' })
} catch (error) {
  if (!extend) throw error
  emit({ Error: 'thread_unavailable' })
}
if (tab) try {
  const newThread = 'https://muse.ai/thread/new'
  const log = tab.getByRole('log', { name: '채팅 메시지' })
  const box = tab.getByRole('textbox', { name: '메시지 보내기', exact: true })
  // Only the composer's short stop control. Conversation titles in the side
  // list are buttons too and can contain the same words; they are longer and
  // end with a time, so they never count as Muse generating.
  const stop = tab.getByRole('button', { name: /^(?!.*\d{1,2}:\d{2}).{0,12}(중지|멈추|중단).{0,8}$/ })
  const prose = log.locator('.hatch-chat-groupable-bubble .prose')
  const media = log.locator('[data-hatch-thread-media][role="button"]:not(.ms-auto *)')
  const mediaCount = async () => base.Bounded ? Math.min(await media.count(), base.MediaUntil) : media.count()
  let refused, partial, counts
  if (extend) {
    // A deleted thread shows an empty log and then redirects to the main
    // chat, which also has an input box. Type only after the saved address
    // has shown its own messages, idle, for three seconds.
    const began = Date.now()
    let loaded = false, idleSince
    while (!refused && Date.now() - began < 12000) {
      await sleep(500)
      const url = tab.url()
      if (url !== extend) refused = threadPattern.test(url) ? 'thread_mismatch' : 'thread_unavailable'
      else if (!(await log.count()) || !(await log.innerText()).trim()) idleSince = undefined
      else if (await stop.count()) refused = 'busy'
      else if (!(await box.count())) { loaded = true; idleSince = undefined }
      else {
        loaded = true
        idleSince ??= Date.now()
        if (Date.now() - idleSince >= 3000) break
      }
    }
    if (!refused && !(idleSince !== undefined && Date.now() - idleSince >= 3000)) refused = loaded ? 'busy' : 'thread_unavailable'
    if (!refused) {
      const answers = await prose.allInnerTexts()
      partial = answers.at(-1)?.trim()
      counts = { Answers: answers.length, Media: await media.count() }
      const before = await log.innerText()
      await box.fill(secret('message'))
      if (tab.url() !== extend || await stop.count()) refused = tab.url() !== extend ? 'thread_mismatch' : 'busy'
      else {
        await box.press('Enter')
        // From here the outcome is uncertain, so a failure is never a refusal.
        const pressed = Date.now()
        while ((await log.innerText()) === before) {
          if (Date.now() - pressed > 6000) throw Error('Message did not appear')
          await sleep(300)
        }
      }
    }
  } else if (!resume) {
    await tab.getByRole('button', { name: '새로운 사이드 채팅' }).click()
    await box.waitFor({ timeout: 10000 })
    if ((await log.innerText()).trim() || tab.url() !== newThread) {
      throw Error('Expected an empty new thread')
    }
    await box.fill(secret('message'))
    if (tab.url() !== newThread) throw Error('Thread changed before send')
    await box.press('Enter')
  }
  if (refused) emit({ Error: refused })
  else {
    const start = Date.now()
    let thread = resume || extend, previous, stableSince, result
    while (Date.now() - start < (resume ? 8000 : 15000)) {
      await sleep(500)
      const url = tab.url()
      if (!thread && url === newThread) continue
      if (!threadPattern.test(url) || (thread && thread !== url)) {
        throw Error('Unexpected thread')
      }
      thread = url
      // A send acknowledges only the new thread. Never wait for generation
      // here or implicitly resend a request whose outcome is uncertain.
      if (!resume) break
      // Ignore the prompt, timestamps and progress messages above the last
      // answer, and everything a continued thread held before this delivery.
      const answers = (await prose.allInnerTexts()).slice(base.Answers, until)
      const text = answers.at(-1)?.trim()
      const hasMedia = !text && (base.Media || base.Bounded ? await mediaCount() > base.Media : await log.locator('[data-hatch-thread-media]').count())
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
    if (result && !(typeof checkOnly === "boolean" && checkOnly)) {
      const count = await mediaCount() - base.Media
      let size = 0
      for (let i = 0; i < Math.min(count, 4); i++) {
        try {
          if (tab.url() !== thread) throw Error('Thread changed')
          await media.nth(base.Media + i).click({ timeout: 5000 })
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
    emit(result || { URL: thread, Pending: true, Text: partial, ...counts })
  }
} finally {
  try { await closeTab(tab) } catch { await tab.evaluate(() => window.close()) }
}
