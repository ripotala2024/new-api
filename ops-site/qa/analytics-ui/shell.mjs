// 外层框架验收：AC-1、AC-2、AC-3（iframe 部分）、AC-9、AC-10、AC-15。
// 用法：node qa/analytics-ui/shell.mjs（环境变量见 lib.mjs）
import assert from 'node:assert/strict'
import { baseURL, check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'

const credentials = await readAdminCredentials()
const browser = await launch()

async function openShell(viewport = viewports.pc) {
  const session = await newPage(browser, viewport)
  await login(session.page, credentials)
  await session.page.waitForSelector('aside[aria-label="主导航"]', { state: 'attached' })
  return session
}

async function activeNavTitle(page) {
  return page.locator('aside[aria-label="主导航"] button[aria-current="page"]').innerText()
}

const pc = await openShell()
const { page } = pc

await check('AC-1 侧栏与顶栏使用分析站视觉', async () => {
  const sidebarBg = await page.locator('aside[aria-label="主导航"]').evaluate((el) => getComputedStyle(el).backgroundColor)
  assert.equal(sidebarBg, 'rgb(16, 30, 49)')
  const active = page.locator('aside[aria-label="主导航"] button[aria-current="page"]')
  assert.equal(await active.evaluate((el) => getComputedStyle(el).backgroundColor), 'rgb(28, 60, 73)')
  const crumb = await page.locator('nav[aria-label="面包屑"]').innerText().catch(() => '')
  const bodyFont = await page.evaluate(() => getComputedStyle(document.documentElement).fontSize)
  assert.equal(bodyFont, '14px')
  await shot(page, 'shell-pc')
  return `sidebar=${sidebarBg} crumb="${crumb.replace(/\s+/g, ' ')}"`
})

await check('AC-2 导航分组与 /api/nav 一致', async () => {
  const groups = await page.evaluate(async () => (await fetch('/api/nav')).json())
  const labels = await page.locator('aside[aria-label="主导航"] nav > div').allInnerTexts()
  const expected = groups.map((group) => group.group)
  for (const name of expected) assert.ok(labels.includes(name), `missing group ${name}`)
  assert.deepEqual(labels.filter((label) => expected.includes(label)), expected)
  const titles = await page.locator('aside[aria-label="主导航"] nav button').allInnerTexts()
  for (const item of groups.flatMap((group) => group.items)) assert.ok(titles.includes(item.title), `missing item ${item.title}`)
  return `${expected.length} groups, ${titles.length} items`
})

await check('AC-2 切换导航不重载、后退恢复', async () => {
  await page.evaluate(() => {
    window.__opsNoReload = true
  })
  const buttons = page.locator('aside[aria-label="主导航"] nav button')
  const count = await buttons.count()
  assert.ok(count >= 3, 'need at least 3 nav items')
  const visited = []
  for (const index of [1, 2, 0]) {
    await buttons.nth(index).click()
    visited.push(await activeNavTitle(page))
  }
  assert.equal(await page.evaluate(() => window.__opsNoReload), true, 'document reloaded')
  await page.goBack()
  await page.waitForFunction((title) => document.querySelector('aside button[aria-current="page"]')?.textContent?.includes(title), visited[1])
  assert.equal(await page.evaluate(() => window.__opsNoReload), true, 'document reloaded on back')
  return `visited ${visited.join(' → ')}, back → ${visited[1]}`
})

await check('AC-2 旧格式与未编码 hash 都能打开对应页面', async () => {
  const groups = await page.evaluate(async () => (await fetch('/api/nav')).json())
  const target = groups.flatMap((group) => group.items).find((item) => item.id === 'channel') ?? groups[0].items[0]
  for (const hash of [`#${encodeURIComponent(target.path)}`, `#${target.path}`]) {
    await page.goto(`${baseURL}/app/${hash}`)
    await page.waitForSelector('aside button[aria-current="page"]')
    assert.equal((await activeNavTitle(page)).trim(), target.title)
  }
  return target.path
})

await check('AC-3 未迁移页面仍以 iframe 承载', async () => {
  const groups = await page.evaluate(async () => (await fetch('/api/nav')).json())
  const legacy = groups.flatMap((group) => group.items).find((item) => item.id === 'channel')
  assert.ok(legacy, 'channel nav item not visible')
  await page.goto(`${baseURL}/app/#${encodeURIComponent(legacy.path)}`)
  const frame = page.locator('section.ops-frame iframe')
  await frame.waitFor()
  assert.equal(await frame.getAttribute('src'), legacy.path)
  return legacy.path
})

// 旧页里的链接落到外壳地址（例如根路径 / 被重定向到 /app/）时，外壳不能被套进 iframe。
// 两种情况：目标 hash 与顶层不同（顶层改为打开目标）；目标与顶层完全相同（重载外壳）。
for (const [label, target] of [
  ['跳到根路径', '/'],
  ['跳到与顶层相同的地址', `/app/#${encodeURIComponent('/f/channel/')}`],
]) {
  await check(`AC-15 iframe ${label}时顶层跳出`, async () => {
    await page.goto(`${baseURL}/app/#${encodeURIComponent('/f/channel/')}`)
    await page.locator('section.ops-frame iframe').waitFor()
    await page.waitForFunction(() => document.querySelector('section.ops-frame iframe')?.contentDocument?.readyState === 'complete')
    const before = page.url()
    await page.evaluate((url) => {
      document.querySelector('section.ops-frame iframe').contentWindow.location.assign(url)
    }, target)
    // 等外壳重新稳定：跳出后要么 URL 改变，要么整页重载；之后检查 iframe 内没有第二个侧栏。
    await page.waitForTimeout(2500)
    await page.waitForSelector('aside button[aria-current="page"]')
    const nested = await page.evaluate(() => Boolean(document.querySelector('section.ops-frame iframe')?.contentDocument?.querySelector('aside[aria-label="主导航"]')))
    assert.equal(nested, false, 'nested shell remains inside iframe')
    return `${before} → ${page.url()}`
  })
}

await check('AC-9 会话失效跳转登录并带回跳地址', async () => {
  const session = await openShell()
  const target = `${baseURL}/app/#${encodeURIComponent('/f/channel/')}`
  await session.page.goto(target)
  await session.page.waitForSelector('aside button[aria-current="page"]')
  await session.context.clearCookies()
  await session.page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')))
  await session.page.waitForURL((url) => url.pathname === '/login', { timeout: 10000 })
  const url = new URL(session.page.url())
  assert.equal(url.searchParams.get('expired'), '1')
  const returnTo = url.searchParams.get('return') ?? ''
  assert.ok(returnTo.startsWith('/app/'), `return=${returnTo}`)
  await session.page.fill('input[name="user"]', credentials.user)
  await session.page.fill('input[name="password"]', credentials.password)
  await Promise.all([session.page.waitForURL((u) => u.pathname.startsWith('/app')), session.page.click('button[type="submit"]')])
  await session.page.waitForSelector('aside button[aria-current="page"]')
  const back = (await activeNavTitle(session.page)).trim()
  await session.context.close()
  assert.equal(back, '渠道管理', 'login did not return to the original page')
  return `return=${returnTo} → ${back}`
})

await check('AC-9 会话过期时直接打开 SPA 深链，登录后回到该页面', async () => {
  const session = await newPage(browser)
  const target = `${baseURL}/app/#${encodeURIComponent('/f/channel/')}`
  await session.page.goto(target)
  await session.page.waitForURL((url) => url.pathname === '/login')
  await session.page.fill('input[name="user"]', credentials.user)
  await session.page.fill('input[name="password"]', credentials.password)
  await Promise.all([session.page.waitForURL((u) => u.pathname.startsWith('/app')), session.page.click('button[type="submit"]')])
  await session.page.waitForSelector('aside button[aria-current="page"]')
  const back = (await activeNavTitle(session.page)).trim()
  await session.context.close()
  assert.equal(back, '渠道管理', 'hash lost after login')
  return back
})

await check('安全：登录回跳不能被构造成外站地址', async () => {
  const session = await newPage(browser)
  // 制表符会被浏览器从 URL 中删掉，'/\t/evil.example' 在浏览器里等同 '//evil.example'。
  for (const evil of ['/\t/evil.example', '//evil.example', '/\\evil.example', 'https://evil.example/']) {
    await session.context.clearCookies()
    await session.page.goto(`${baseURL}/login?return=${encodeURIComponent(evil)}`)
    await session.page.fill('input[name="user"]', credentials.user)
    await session.page.fill('input[name="password"]', credentials.password)
    await Promise.all([session.page.waitForURL((u) => !u.pathname.startsWith('/login')), session.page.click('button[type="submit"]')])
    assert.equal(new URL(session.page.url()).origin, new URL(baseURL).origin, `left site for return=${JSON.stringify(evil)}`)
  }
  await session.context.close()
})

await check('AC-10 390px 抽屉、底部入口、无整页横向溢出', async () => {
  const mobile = await openShell(viewports.mobile)
  const p = mobile.page
  const aside = p.locator('aside[aria-label="主导航"]')
  assert.equal(await aside.isVisible(), false, 'sidebar should be hidden on mobile')
  await p.click('button[aria-label="打开导航"]')
  assert.equal(await aside.isVisible(), true, 'drawer did not open')
  await shot(p, 'shell-mobile-drawer')
  await p.click('button[aria-label="关闭导航"]', { position: { x: 360, y: 400 } })
  assert.equal(await aside.isVisible(), false, 'drawer did not close')
  const tabs = await p.locator('nav[aria-label="常用入口"] button').count()
  assert.ok(tabs >= 2 && tabs <= 4, `bottom tabs=${tabs}`)
  const overflow = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  assert.ok(overflow <= 0, `horizontal overflow ${overflow}px`)
  await shot(p, 'shell-mobile')
  await mobile.context.close()
  return `bottom tabs=${tabs}`
})

const pageErrors = pc.errors.filter((text) => !text.includes('Failed to load resource'))
await check('控制台无脚本错误', async () => {
  assert.deepEqual(pageErrors, [])
})

await browser.close()
process.exitCode = await writeResults('shell')
