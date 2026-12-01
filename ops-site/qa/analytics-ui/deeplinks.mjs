// AC-5 端到端：未登录访客打开旧地址（书签、钉钉告警链接）→ 登录 → 落到外壳中的同一原生页面。
// 需要被测实例运行本 PR 的二进制（旧地址由 Go 重定向）。页面接口用模拟数据，写请求不会发出。
import assert from 'node:assert/strict'
import { baseURL, check, launch, newPage, readAdminCredentials, writeResults } from './lib.mjs'
import { json } from './fixtures.mjs'
import { errmon as errmonFx } from './fixtures-errmon.mjs'
import { latmon as latmonFx } from './fixtures-latmon.mjs'

const credentials = await readAdminCredentials()
const browser = await launch()

async function mock(page) {
  await page.route('**/f/errmon/api/**', (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace(/^\/f\/errmon\/api/, '')
    const match = path.match(/^\/events\/(\d+)$/)
    if (match) return json(route, errmonFx.event(Number(match[1])))
    if (path === '/stations') return json(route, errmonFx.stations)
    if (path === '/currency') return json(route, errmonFx.currency)
    if (path === '/overview') return json(route, errmonFx.overview(''))
    if (path === '/events') return json(route, errmonFx.events(Object.fromEntries(url.searchParams)))
    return json(route, { items: [], total: 0, page: 1, page_size: 20 })
  }).catch(() => undefined)
  await page.route('**/f/latmon/api/**', (route) => {
    const url = new URL(route.request().url())
    const path = url.pathname.replace(/^\/f\/latmon\/api/, '')
    if (path === '/stations') return json(route, latmonFx.stations ?? { stations: [] })
    if (path === '/config') return json(route, latmonFx.config ?? {})
    if (path === '/overview') return json(route, latmonFx.overview ?? {})
    const samples = path.match(/^\/events\/(\d+)\/samples$/)
    if (samples) return json(route, latmonFx.samples(Number(samples[1]), url.searchParams, 300))
    if (path === '/events') return json(route, latmonFx.events ? latmonFx.events(url.searchParams) : { items: [], total: 0 })
    const one = path.match(/^\/events\/(\d+)$/)
    if (one && latmonFx.event) return json(route, latmonFx.event(Number(one[1])))
    return json(route, {})
  }).catch(() => undefined)
  await page.route('**/f/logaggr/api/**', (route) => json(route, { nodes: [] })).catch(() => undefined)
}

async function loginFromLegacyURL(target) {
  const session = await newPage(browser)
  await mock(session.page)
  await session.page.goto(`${baseURL}${target}`)
  await session.page.waitForURL((url) => url.pathname === '/login')
  const returnTo = new URL(session.page.url()).searchParams.get('return')
  assert.equal(returnTo, target, 'login page lost the original address')
  await session.page.fill('input[name="user"]', credentials.user)
  await session.page.fill('input[name="password"]', credentials.password)
  await Promise.all([session.page.waitForURL((url) => url.pathname === '/app/'), session.page.click('button[type="submit"]')])
  await session.page.waitForSelector('aside button[aria-current="page"]')
  return session
}

await check('AC-5 钉钉报错告警链接：登录后打开该事件详情', async () => {
  const { context, page } = await loginFromLegacyURL('/f/errmon/detail?event=101')
  assert.equal(decodeURIComponent(new URL(page.url()).hash.slice(1)), '/f/errmon/detail?event=101')
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '报错监控')
  await page.waitForFunction(() => document.querySelector('nav[aria-label="面包屑"]')?.textContent?.includes('事件详情'))
  assert.equal(await page.locator('main iframe').count(), 0)
  const body = await page.locator('main').innerText()
  assert.ok(body.includes('101') || body.includes(errmonFx.event(101).channel_name ?? '___'), 'event 101 not shown')
  await context.close()
  return page.url()
})

await check('AC-5 钉钉延迟告警链接：登录后打开该事件样本', async () => {
  const { context, page } = await loginFromLegacyURL('/f/latmon/?event=12')
  assert.equal(decodeURIComponent(new URL(page.url()).hash.slice(1)), '/f/latmon/?event=12')
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '延迟预警')
  await page.waitForSelector('[role="dialog"]')
  assert.equal(await page.locator('main iframe').count(), 0)
  await context.close()
})

for (const [target, title] of [
  ['/f/dashboard/', '渠道健康'],
  ['/f/userbalance/', '用户余额监控'],
  ['/f/datasource/monitor', '渠道余额监控'],
  ['/f/errmon/', '报错监控'],
]) {
  await check(`AC-5 书签 ${target}`, async () => {
    const { context, page } = await loginFromLegacyURL(target)
    assert.equal(decodeURIComponent(new URL(page.url()).hash.slice(1)), target)
    assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), title)
    assert.equal(await page.locator('main iframe').count(), 0)
    await context.close()
  })
}

await browser.close()
process.exitCode = await writeResults('deeplinks')
