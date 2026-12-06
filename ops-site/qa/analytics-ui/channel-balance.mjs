// 渠道余额监控原生页验收（T-06）：AC-3/4/6/7/8/10/14/16、控制台检查，以及一次直连数据副本的只读冒烟。
// 安全约束：写接口（test-connection、monitor/config、monitor/ack）全部在浏览器内应答，永远不发到后端——
// test-connection 会用库里保存的密钥访问真实上游。读接口在模拟模式下返回 fixtures-channel-balance.mjs，
// 在冒烟模式下透传到数据副本。
import assert from 'node:assert/strict'
import { check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'
import { delay, json, overrideNavLevel, text, userbalance as ubFixtures } from './fixtures.mjs'
import * as fx from './fixtures-channel-balance.mjs'

const credentials = await readAdminCredentials()
const browser = await launch()
const API = '/f/datasource/api'
const RETURN_TO = `/app/#${encodeURIComponent('/f/datasource/monitor')}`
const READONLY_TITLE = '只读权限，无法操作'
const DANGER_BG = 'oklch(0.586 0.253 17.585)' // Tailwind rose-600
const sessions = []

async function answerWrite(route, url, request, state) {
  if (url.pathname === `${API}/upstream/test-connection`) {
    state.inflight += 1
    state.maxInflight = Math.max(state.maxInflight, state.inflight)
    await delay(state.testDelay)
    state.inflight -= 1
    if (state.forbid) return text(route, 'forbidden', 403)
    const { id } = JSON.parse(request.postData() || '{}')
    return json(route, state.testOverrides[id] ?? fx.testConnection(id))
  }
  await delay(state.writeDelay)
  if (state.forbid) return text(route, 'forbidden', 403)
  return json(route, { ok: true })
}

function mockDatasource(page, passThroughReads) {
  const state = {
    requests: [],
    failList: null,
    forbid: false,
    writeDelay: 0,
    testDelay: 0,
    testOverrides: {},
    trendFailOnce: new Set([103]),
    inflight: 0,
    maxInflight: 0,
  }
  void page.route('**/f/datasource/api/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const method = request.method()
    state.requests.push({
      method,
      path: url.pathname,
      params: Object.fromEntries(url.searchParams),
      body: request.postData(),
      at: Date.now(),
    })
    if (method !== 'GET') {
      if (passThroughReads) return text(route, 'blocked by qa: writes never reach the backend', 418)
      return answerWrite(route, url, request, state)
    }
    if (passThroughReads) return route.continue()
    if (url.pathname === `${API}/upstream/targets`) {
      const fail = state.failList
      state.failList = null
      if (fail) return fail.json ? json(route, fail.json, fail.status) : text(route, fail.text, fail.status)
      return json(route, { targets: fx.targets() })
    }
    const trend = url.pathname.match(/\/upstream\/targets\/(\d+)\/trend$/)
    if (trend) {
      const id = Number(trend[1])
      if (state.trendFailOnce.delete(id)) return json(route, { error: 'database is locked', code: 'upstream_error' }, 500)
      return json(route, fx.trend(id))
    }
    return route.continue()
  })
  // 移动端分段会跳到用户余额页：用 T-02 的模拟数据，不让它去拉真实主站。
  void page.route('**/f/userbalance/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (route.request().method() !== 'GET') return json(route, { ok: true })
    if (url.pathname.endsWith('/api/stations')) return json(route, ubFixtures.stations)
    if (url.pathname.endsWith('/api/overview')) return json(route, ubFixtures.overview(url.searchParams.get('kind') ?? ''))
    return json(route, {})
  })
  return state
}

async function openPage({ viewport = viewports.pc, readonly = false, passThroughReads = false } = {}) {
  const session = await newPage(browser, viewport)
  sessions.push(session)
  if (readonly) await overrideNavLevel(session.page, ['datasource-monitor'], 'read')
  // 被拦截的请求看不到浏览器补的 Cache-Control 头，改为记录每次 fetch 传入的 cache 选项（旧页手动刷新用 no-store）。
  await session.page.addInitScript(() => {
    const original = window.fetch
    window.__opsFetchLog = []
    window.fetch = function (input, init) {
      const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
      window.__opsFetchLog.push({ url, cache: init?.cache ?? 'default' })
      return original.call(this, input, init)
    }
  })
  const state = mockDatasource(session.page, passThroughReads)
  await login(session.page, credentials, RETURN_TO)
  await session.page.waitForSelector('h1:has-text("渠道余额监控")')
  await session.page.waitForSelector('text=被监控站点')
  if (!passThroughReads) await session.page.waitForSelector('main >> text=重点渠道 A')
  return { ...session, state }
}

const listRequests = (state) => state.requests.filter((item) => item.method === 'GET' && item.path === `${API}/upstream/targets`)
const trendRequests = (state, id) => state.requests.filter((item) => item.method === 'GET' && item.path === `${API}/upstream/targets/${id}/trend`)
const writes = (state, fragment) => state.requests.filter((item) => item.method !== 'GET' && item.path.includes(fragment))
const rowOf = (page, name, extra) => {
  const row = page.locator('main table tbody tr', { hasText: name })
  return extra ? row.filter({ hasText: extra }) : row
}
const rowNames = (page) => page.locator('main table tbody tr td:first-child button').allInnerTexts()
const balanceCells = (page) => page.locator('main table tbody tr td:nth-child(2)').allInnerTexts()
const drawer = (page) => page.locator('section[role="dialog"]')
// 列表请求依次使用的 cache 选项。
const listCacheModes = (page) =>
  page.evaluate(() => window.__opsFetchLog.filter((item) => item.url.includes('/f/datasource/api/upstream/targets?view=monitor')).map((item) => item.cache))

async function waitToast(page, value) {
  const toast = page.locator('[role="status"]', { hasText: value })
  await toast.waitFor({ timeout: 8000 })
  return toast
}

async function isErrToast(toast) {
  return ((await toast.getAttribute('class')) ?? '').includes('bg-rose-50')
}

async function openTrend(page, name) {
  await rowOf(page, name).locator('td:nth-child(3)').click()
  await drawer(page).waitFor()
  await page.waitForFunction(() => !document.querySelector('section[role="dialog"]')?.textContent?.includes('加载中…'))
  return drawer(page)
}

async function closeDrawer(page) {
  await page.keyboard.press('Escape')
  await drawer(page).waitFor({ state: 'detached' })
}

// 每项检查之后把页面恢复到无弹层状态：上一项失败时残留的抽屉、弹窗、确认框不能把后面的检查一起拖垮。
async function resetOverlays(page, state) {
  state.forbid = false
  state.writeDelay = 0
  state.testDelay = 0
  state.failList = null
  for (let i = 0; i < 4; i += 1) {
    const confirm = page.locator('[role="alertdialog"] button:has-text("取消")')
    if (await confirm.count()) {
      await confirm.first().click().catch(() => undefined)
      continue
    }
    const close = page.locator('section[role="dialog"] button[aria-label="关闭"]')
    if (!(await close.count())) return
    await close.first().click().catch(() => undefined)
    await delay(200)
  }
}

async function pcCheck(id, fn) {
  await check(id, fn)
  await resetOverlays(page, state)
}

// ---------- PC，模拟数据，有写权限 ----------
const pc = await openPage()
const { page, state } = pc

await pcCheck('AC-3 原生渲染：内容区没有 iframe，侧栏高亮「渠道余额监控」', async () => {
  const url = new URL(page.url())
  assert.equal(url.pathname, '/app/')
  assert.equal(decodeURIComponent(url.hash.slice(1)), '/f/datasource/monitor')
  assert.equal(await page.locator('main iframe').count(), 0)
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '渠道余额监控')
  return url.hash
})

await pcCheck('AC-4 列表请求只有 GET /upstream/targets?view=monitor，加载时不发其他业务请求', async () => {
  const list = listRequests(state)
  assert.ok(list.length >= 1, 'targets not requested')
  for (const item of list) assert.deepEqual(item.params, { view: 'monitor' })
  const others = state.requests.filter((item) => item.path !== `${API}/upstream/targets` && !item.path.startsWith(`${API}/linked/`))
  assert.deepEqual(others.map((item) => `${item.method} ${item.path}`), [])
  return `${list.length} 次`
})

await pcCheck('AC-4 表头、副标题、表头说明、默认排序（重点渠道置顶 + 当前余额降序）', async () => {
  const headers = (await page.locator('main table thead th').allInnerTexts()).map((value) => value.replace(/[▲▼\s]/g, ''))
  assert.deepEqual(headers, ['站点', '当前余额', '阈值', '今日消耗', '近7日', '本月', '累计', '最近检查', '状态', '操作'])
  assert.deepEqual(await rowNames(page), fx.defaultOrder)
  const sorted = await page.locator('main table thead th[aria-sort="descending"]').innerText()
  assert.equal(sorted.replace(/[▲▼\s]/g, ''), '当前余额')
  const body = await page.locator('main').innerText()
  assert.ok(body.includes('5 分钟采集一次余额 · 低于阈值钉钉通知 · 点击行展开 7 日趋势 · 站点信息见「上游站点」页'), 'subtitle')
  assert.ok(body.includes('点击表头排序 · 点击行展开趋势'), 'table hint')
  await shot(page, 'channel-balance-pc')
})

await pcCheck('AC-4 单元格：$x.xx 金额、余额颜色、相对时间、状态徽标与告警控件', async () => {
  const expectParts = {
    '重点渠道 A': ['★', 'https://***.com', '$12.50', '$50.00', '$2.40', '$26.30', '$88.80', '$1520.75', '⚠ 低于阈值', '🔕 静默', '刷新', '配置'],
    '渠道 B': ['https://***.ai:8443', '$820.40', '$100.00', '$15.25', '$96.50', '$301.00', '$4210.60', '3小时前', '正常', '已确认'],
    '渠道 C': ['$-12.34', '$0.00', '2天前', '正常'],
    'RPA 渠道 D': ['—', '$200.00', '未知', '🔕 静默'],
    'RPA 渠道 E': ['$300.00', '$5.50', '$30.00', '$80.00', '$400.00', '正常'],
  }
  for (const [name, parts] of Object.entries(expectParts)) {
    const row = await rowOf(page, name).innerText()
    for (const part of parts) assert.ok(row.includes(part), `${name} missing ${part}`)
  }
  assert.equal((await rowOf(page, '重点渠道 A').locator('td:nth-child(8)').innerText()).trim(), '2分钟前')
  assert.match((await rowOf(page, 'RPA 渠道 E').locator('td:nth-child(8)').innerText()).trim(), /^\d+秒前$/)
  assert.equal((await rowOf(page, 'RPA 渠道 D').locator('td:nth-child(8)').innerText()).trim(), '—')
  assert.ok(!(await rowOf(page, '渠道 B').innerText()).includes('🔕'), 'acked alerts must not offer silence')
  assert.ok(!(await rowOf(page, 'RPA 渠道 E').innerText()).includes('已确认'), 'no alerts → no alert control')
  const tone = async (name) => (await rowOf(page, name).locator('td:nth-child(2) span').first().getAttribute('class')) ?? ''
  assert.ok((await tone('重点渠道 A')).includes('text-rose-600'), 'below threshold → red')
  assert.ok((await tone('渠道 C')).includes('text-rose-600'), 'negative → red')
  assert.ok((await tone('渠道 B')).includes('text-emerald-600'), 'ok → green')
  assert.equal(await rowOf(page, 'RPA 渠道 D').locator('td:nth-child(2) span').count(), 0, 'null balance → plain —')
  assert.equal(await rowOf(page, '重点渠道 A').locator('td:first-child [title="重点渠道"]').count(), 1)
})

await pcCheck('AC-4 排序：点当前列切换升降序、点其他列改为升序，重点渠道始终置顶', async () => {
  const header = (title) => page.locator('main table thead th button', { hasText: title })
  await header('最近检查').click()
  assert.deepEqual(await rowNames(page), ['重点渠道 A', 'RPA 渠道 D', '渠道 C', '渠道 B', 'RPA 渠道 E'])
  await header('最近检查').click()
  assert.deepEqual(await rowNames(page), ['重点渠道 A', 'RPA 渠道 E', '渠道 B', '渠道 C', 'RPA 渠道 D'])
  await header('当前余额').click()
  assert.deepEqual(await rowNames(page), ['重点渠道 A', '渠道 C', 'RPA 渠道 D', 'RPA 渠道 E', '渠道 B'])
  await header('当前余额').click()
  assert.deepEqual(await rowNames(page), fx.defaultOrder)
  assert.equal(await page.locator('main table thead th:has-text("状态") button').count(), 0, '状态 not sortable')
  assert.equal(await page.locator('main table thead th:has-text("操作") button').count(), 0, '操作 not sortable')
})

await pcCheck('AC-4 趋势：点行打开，接口路径、图表、风险跑道、四格指标、联系人；行高亮；再次打开走缓存', async () => {
  const before = trendRequests(state, 101).length
  const panel = await openTrend(page, '重点渠道 A')
  assert.equal(trendRequests(state, 101).length, before + 1)
  assert.deepEqual(trendRequests(state, 101).at(-1).params, {})
  const body = await panel.innerText()
  const parts = ['重点渠道 A', 'https://***.com', '近 7 日趋势', '余额', '日消耗', `${fx.trendAExpect.days}天`, '预计可用',
    `按近 7 日均耗 ${fx.trendAExpect.avgText}/日 · 当前余额 $12.50`, '今日消耗', '$2.00', '近 7 日消耗', '$26.30',
    '本月消耗', '$88.80', '累计消耗', '$1520.75', '联系方式 微信', '联系人 wx_ops', '开票 在线']
  for (const part of parts) assert.ok(body.includes(part), `missing ${part}`)
  assert.ok(!body.includes('暂不采集真实消耗'), 'new-api site shows no site-type note')
  const svg = panel.locator('svg[aria-label="余额与日消耗趋势"]')
  assert.equal(await svg.locator('path[fill="#7c6bd6"]').count(), 7, '8 days, one of them zero → 7 bars')
  const daily = fx.trend(101).daily
  const svgText = (await svg.textContent()) ?? ''
  assert.ok(svgText.includes(daily[0].Date) && svgText.includes(daily.at(-1).Date), 'x axis first/last date')
  assert.ok(((await rowOf(page, '重点渠道 A').getAttribute('class')) ?? '').includes('bg-teal-50'), 'open row highlighted')
  const box = await svg.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + 50)
  await page.waitForFunction(() => /\d{4}-\d{2}-\d{2} \d{2}:\d{2}\s*\$\d+\.\d{2}\s*余额/.test(document.querySelector('section[role="dialog"]')?.innerText ?? ''))
  await page.mouse.move(box.x + box.width - 14, box.y + 150)
  await page.waitForFunction((date) => {
    const value = document.querySelector('section[role="dialog"]')?.innerText ?? ''
    return value.includes(`${date}`) && value.includes('日末余额')
  }, daily.at(-1).Date)
  await shot(page, 'channel-balance-trend')
  await closeDrawer(page)
  await openTrend(page, '重点渠道 A')
  assert.equal(trendRequests(state, 101).length, before + 1, 'second open must use the cache')
  await page.mouse.click(5, 400)
  await drawer(page).waitFor({ state: 'detached' })
})

await pcCheck('AC-4 趋势空态、失败重试、欠费跑道、站点类型说明', async () => {
  let panel = await openTrend(page, '渠道 B')
  let body = await panel.innerText()
  assert.ok(body.includes('暂无采集数据') && body.includes('预计可用') && !body.includes('联系方式'), 'B empty trend')
  await closeDrawer(page)

  panel = await openTrend(page, '渠道 C')
  assert.ok((await panel.innerText()).includes('趋势加载失败：database is locked'), 'C first load fails')
  await closeDrawer(page)
  panel = await openTrend(page, '渠道 C')
  body = await panel.innerText()
  assert.equal(trendRequests(state, 103).length, 2, 'failed trend is retried on reopen')
  assert.ok(body.includes('已欠费') && body.includes('请尽快充值'), 'owing runway')
  assert.ok(body.includes('站点类型「sub2api」暂不采集真实消耗，消耗数据为空属预期。'), 'sub2api note')
  await closeDrawer(page)

  panel = await openTrend(page, 'RPA 渠道 D')
  body = await panel.innerText()
  assert.ok(body.includes('暂无采集数据') && body.includes('站点类型「rpa」暂不采集真实消耗，消耗数据为空属预期。'), 'D note')
  await closeDrawer(page)

  panel = await openTrend(page, 'RPA 渠道 E')
  body = await panel.innerText()
  assert.ok(!body.includes('暂不采集真实消耗'), 'E has scraped consumption → no "empty consumption" note')
  const chartText = (await panel.locator('svg[aria-label="余额与日消耗趋势"]').textContent()) ?? ''
  assert.ok(chartText.includes('暂无日表数据'), 'E chart: balance only, no daily rows')
  await closeDrawer(page)
})

await pcCheck('AC-4 行内刷新成功：POST {id}，行内「✓ 余额」、内存余额与状态、提示「已刷新」、趋势缓存作废', async () => {
  const before = writes(state, '/upstream/test-connection').length
  await rowOf(page, '重点渠道 A').locator('button:has-text("刷新")').click()
  const toast = await waitToast(page, '已刷新')
  assert.equal(await isErrToast(toast), false)
  const posts = writes(state, '/upstream/test-connection')
  assert.equal(posts.length, before + 1)
  assert.deepEqual(JSON.parse(posts.at(-1).body), { id: 101 })
  const row = rowOf(page, '重点渠道 A')
  assert.ok((await row.innerText()).includes('✓ 余额 $11.80'), 'row note')
  assert.equal((await row.locator('td:nth-child(2)').innerText()).trim(), '$11.80')
  assert.match(await row.locator('td:nth-child(8)').innerText(), /^\d+秒前$/)
  assert.ok((await row.innerText()).includes('⚠ 低于阈值'))
  const trendsBefore = trendRequests(state, 101).length
  await openTrend(page, '重点渠道 A')
  assert.equal(trendRequests(state, 101).length, trendsBefore + 1, 'trend refetched after row refresh')
  await closeDrawer(page)
})

await pcCheck('AC-4 行内刷新失败：行内「✗ 原因」，错误提示为 err 样式（旧页误用 error）', async () => {
  await rowOf(page, 'RPA 渠道 D').locator('button:has-text("刷新")').click()
  const toast = await waitToast(page, 'rpa: cdp endpoint unreachable')
  assert.equal(await isErrToast(toast), true)
  assert.ok((await rowOf(page, 'RPA 渠道 D').innerText()).includes('✗ rpa: cdp endpoint unreachable'))
})

await pcCheck('AC-4 行内刷新按后端口径重算状态：阈值 0 时负余额仍为「正常」', async () => {
  state.testOverrides[103] = { ok: true, balance: -5, base_url: 'https://upstream.example', used_saved_url: true }
  await rowOf(page, '渠道 C').locator('button:has-text("刷新")').click()
  await waitToast(page, '已刷新')
  delete state.testOverrides[103]
  const row = rowOf(page, '渠道 C')
  assert.equal((await row.locator('td:nth-child(2)').innerText()).trim(), '$-5.00')
  assert.ok(((await row.locator('td:nth-child(2) span').getAttribute('class')) ?? '').includes('text-rose-600'))
  const status = await row.locator('td:nth-child(9)').innerText()
  assert.ok(status.includes('正常') && !status.includes('低于阈值'), status)
})

await pcCheck('AC-4 / AC-16 顶部刷新：列表 → 逐站顺序测余额（含进度）→ 列表；连点两次只跑一轮', async () => {
  state.testDelay = 350
  state.maxInflight = 0
  const postsBefore = writes(state, '/upstream/test-connection').length
  const listBefore = listRequests(state).length
  const modesBefore = (await listCacheModes(page)).length
  const button = page.locator('button[title="立即重新拉取余额与消耗"]')
  await button.evaluate((element) => {
    element.click()
    element.click()
  })
  await page.waitForFunction(() => document.querySelector('main table')?.textContent?.includes('测试中 (1/5)…'))
  assert.equal(await button.isDisabled(), true, 'button disabled while refreshing')
  const toast = await waitToast(page, '刷新完成，2 个站点采集失败')
  assert.equal(await isErrToast(toast), false, 'summary toast is neutral like the old page')
  const posts = writes(state, '/upstream/test-connection').slice(postsBefore)
  assert.deepEqual(posts.map((item) => JSON.parse(item.body)), [{ id: 101 }, { id: 102 }, { id: 103 }, { id: 104 }, { id: 105 }])
  assert.equal(state.maxInflight, 1, 'test-connection requests overlapped')
  const lists = listRequests(state).slice(listBefore)
  assert.equal(lists.length, 2, `list reloads: ${lists.length}`)
  assert.ok(lists[0].at <= posts[0].at && lists[1].at >= posts.at(-1).at, 'list → tests → list')
  assert.deepEqual((await listCacheModes(page)).slice(modesBefore), ['no-store', 'no-store'], 'manual list loads bypass the cache')
  const table = await page.locator('main table').innerText()
  for (const note of ['✓ 余额 $11.80', '✓ 余额 $815.00', '✗ upstream status 401: invalid token', '✗ rpa: cdp endpoint unreachable', '✓ 余额 $299.50']) {
    assert.ok(table.includes(note), `missing note ${note}`)
  }
  assert.equal((await rowOf(page, '重点渠道 A').locator('td:nth-child(2)').innerText()).trim(), '$12.50', 'final reload shows stored value')
  await shot(page, 'channel-balance-refresh')
  await page.waitForFunction(() => !document.querySelector('button[title="立即重新拉取余额与消耗"]')?.hasAttribute('disabled'))
  state.testDelay = 0
  return `ids ${posts.map((item) => JSON.parse(item.body).id).join(',')} · 两次手动列表请求 cache=no-store`
})

await pcCheck('AC-7 配置弹窗：点遮罩与 ESC 不关闭，已填内容保留，右上角关闭键关闭且不提交', async () => {
  await rowOf(page, '渠道 B').locator('button:has-text("配置")').click()
  const dialog = page.locator('section[role="dialog"]')
  await dialog.waitFor()
  await dialog.locator('label:has-text("告警阈值") input').fill('77')
  await dialog.locator('label:has-text("联系人") input').fill('typed')
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await dialog.isVisible(), true, 'form dialog closed by overlay/ESC')
  assert.equal(await dialog.locator('label:has-text("告警阈值") input').inputValue(), '77')
  assert.equal(await dialog.locator('label:has-text("联系人") input').inputValue(), 'typed')
  await dialog.locator('button[aria-label="关闭"]').click()
  assert.equal(await page.locator('section[role="dialog"]').count(), 0)
  assert.equal(writes(state, '/monitor/config/').length, 0)
})

await pcCheck('AC-4 配置弹窗：标题、回填、占位与提示、PUT 体（去首尾空格）、成功后关闭并重新拉列表', async () => {
  await rowOf(page, '重点渠道 A').locator('button:has-text("配置")').click()
  const dialog = page.locator('section[role="dialog"]')
  await dialog.waitFor()
  const body = await dialog.innerText()
  assert.ok(body.includes('监控配置：重点渠道 A') && body.includes('余额低于此值钉钉通知；0=不告警'))
  const field = (label) => dialog.locator(`label:has-text("${label}") input`)
  assert.equal(await field('告警阈值').inputValue(), '50')
  assert.equal(await field('联系方式').inputValue(), '微信')
  assert.equal(await field('联系人').inputValue(), 'wx_ops')
  assert.equal(await field('开票方式').inputValue(), '在线')
  assert.equal(await field('联系方式').getAttribute('placeholder'), '如：微信')
  assert.equal(await field('联系人').getAttribute('placeholder'), '如：wxid_xxx')
  assert.equal(await field('开票方式').getAttribute('placeholder'), '如：在线')
  assert.equal(await field('告警阈值').getAttribute('step'), '0.01')
  await shot(page, 'channel-balance-config')
  await field('告警阈值').fill('60.5')
  await field('联系人').fill('  wx_new  ')
  await field('开票方式').fill('')
  const listBefore = listRequests(state).length
  await dialog.locator('button:has-text("保存")').click()
  await waitToast(page, '已保存')
  const put = writes(state, '/monitor/config/').at(-1)
  assert.equal(put.method, 'PUT')
  assert.equal(put.path, `${API}/monitor/config/101`)
  assert.deepEqual(JSON.parse(put.body), { threshold: 60.5, contact_type: '微信', contact: 'wx_new', invoice_type: '' })
  await dialog.waitFor({ state: 'detached' })
  await delay(300)
  assert.equal(listRequests(state).length, listBefore + 1, 'list reloaded after save')
  const modes = await listCacheModes(page)
  assert.equal(modes[0], 'default', 'initial load uses the default cache mode')
  assert.equal(modes.at(-1), 'default', 'reload after save is not a manual refresh')
  return put.body
})

await pcCheck('AC-16 配置保存提交中：按钮禁用，连点只发一次 PUT', async () => {
  state.writeDelay = 1500
  await rowOf(page, '渠道 B').locator('button:has-text("配置")').click()
  const dialog = page.locator('section[role="dialog"]')
  await dialog.waitFor()
  const before = writes(state, '/monitor/config/').length
  await dialog.locator('button:has-text("保存")').evaluate((element) => {
    element.click()
    element.click()
  })
  assert.equal(await dialog.locator('button:has-text("保存中…")').isDisabled(), true)
  await dialog.waitFor({ state: 'detached', timeout: 8000 })
  assert.equal(writes(state, '/monitor/config/').length, before + 1)
  assert.equal(writes(state, '/monitor/config/').at(-1).path, `${API}/monitor/config/102`)
  state.writeDelay = 0
})

await pcCheck('AC-6 静默确认框：文案、遮罩与 ESC 不关闭、危险样式、取消不发请求、点击不冒泡成展开', async () => {
  await rowOf(page, '重点渠道 A').locator('button:has-text("🔕 静默")').click()
  const confirm = page.locator('[role="alertdialog"]')
  await confirm.waitFor()
  const body = await confirm.innerText()
  assert.ok(body.includes('请确认'))
  assert.ok(body.includes('确认静默该站点当前全部告警？条件恢复后自动重置，下次再触发会重新提醒。'))
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await confirm.isVisible(), true, 'confirm closed by overlay/ESC')
  assert.equal(await confirm.locator('button:has-text("确认")').evaluate((element) => getComputedStyle(element).backgroundColor), DANGER_BG)
  await shot(page, 'channel-balance-confirm')
  const before = writes(state, '/monitor/ack/').length
  await confirm.locator('button:has-text("取消")').click()
  await delay(300)
  assert.equal(writes(state, '/monitor/ack/').length, before)
  assert.equal(await drawer(page).count(), 0, 'silence click leaked into a row click')
})

await pcCheck('AC-4 静默：POST /monitor/ack/{id} 无请求体，提示「已确认静默」并重新拉列表', async () => {
  const listBefore = listRequests(state).length
  await rowOf(page, '重点渠道 A').locator('button:has-text("🔕 静默")').click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  await waitToast(page, '已确认静默')
  const post = writes(state, '/monitor/ack/').at(-1)
  assert.equal(post.method, 'POST')
  assert.equal(post.path, `${API}/monitor/ack/101`)
  assert.equal(post.body, null)
  await delay(300)
  assert.equal(listRequests(state).length, listBefore + 1)
})

await pcCheck('AC-16 静默提交中：静默按钮禁用，只发一次', async () => {
  state.writeDelay = 1500
  const before = writes(state, '/monitor/ack/').length
  const button = rowOf(page, 'RPA 渠道 D').locator('button:has-text("🔕 静默")')
  await button.click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  assert.equal(await button.isDisabled(), true)
  await button.click({ force: true, timeout: 2000 }).catch(() => undefined)
  await rowOf(page, 'RPA 渠道 D').locator('button:has-text("🔕 静默"):not([disabled])').waitFor({ timeout: 8000 })
  assert.equal(writes(state, '/monitor/ack/').length, before + 1)
  assert.equal(writes(state, '/monitor/ack/').at(-1).path, `${API}/monitor/ack/104`)
  state.writeDelay = 0
})

await pcCheck('AC-14 列表 500：错误横幅、原数据保留、重试恢复', async () => {
  const before = await rowNames(page)
  state.failList = { status: 500, json: { error: 'database is locked', code: 'upstream_error' } }
  await page.click('button[title="刷新当前页面"]')
  await page.waitForSelector('[role="alert"]:has-text("database is locked")')
  assert.deepEqual(await rowNames(page), before, 'rows changed on error')
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.waitForSelector('[role="alert"]', { state: 'detached' })
})

await pcCheck('AC-14 列表 503 纯文本：横幅显示可读原因（旧页显示 JSON 解析错误）', async () => {
  state.failList = { status: 503, text: 'datasource store unavailable (check OPS_SECRET_KEY)' }
  await page.click('button[title="刷新当前页面"]')
  await page.waitForSelector('[role="alert"]:has-text("datasource store unavailable (check OPS_SECRET_KEY)")')
  assert.equal((await rowNames(page)).length, 5)
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.waitForSelector('[role="alert"]', { state: 'detached' })
})

await pcCheck('AC-14 写请求 403：保存、行内刷新、静默都提示可读原因，弹窗与已填内容保留，表格数据不变', async () => {
  const reason = '当前账号没有执行该操作的权限（403）'
  const balancesBefore = await balanceCells(page)
  state.forbid = true
  await rowOf(page, '重点渠道 A').locator('button:has-text("配置")').click()
  const dialog = page.locator('section[role="dialog"]')
  await dialog.waitFor()
  await dialog.locator('label:has-text("告警阈值") input').fill('99')
  await dialog.locator('button:has-text("保存")').click()
  let toast = await waitToast(page, `保存失败：${reason}`)
  assert.equal(await isErrToast(toast), true)
  assert.equal(await dialog.isVisible(), true, 'dialog must stay open')
  assert.equal(await dialog.locator('label:has-text("告警阈值") input').inputValue(), '99')
  await dialog.locator('button:has-text("取消")').click()

  // 静默与行内刷新的提示文本相同，按完整文本匹配，避免把上一条提示当成这一条。
  const exactToast = () =>
    page.waitForFunction((text) => [...document.querySelectorAll('[role="status"]')].some((el) => el.textContent === text && el.className.includes('bg-rose-50')), reason)
  await rowOf(page, '重点渠道 A').locator('button:has-text("🔕 静默")').click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  await exactToast()

  await rowOf(page, '渠道 B').locator('button:has-text("刷新")').click()
  await rowOf(page, '渠道 B', `✗ ${reason}`).waitFor()
  await exactToast()
  assert.deepEqual(await balanceCells(page), balancesBefore)
  state.forbid = false
})

await check('控制台无脚本错误（PC）', async () => {
  assert.deepEqual(pc.errors.filter((item) => !item.includes('Failed to load resource')), [])
})
await pc.context.close()

// ---------- 只读账号 ----------
await check('AC-8 只读：顶部刷新、行内刷新、静默、保存禁用并提示「只读权限，无法操作」；配置可查看；不发写请求', async () => {
  const ro = await openPage({ readonly: true })
  const p = ro.page
  const controls = p.locator('main button:not([title="刷新当前页面"])', { hasText: /刷新|🔕 静默/ })
  const count = await controls.count()
  assert.equal(count, 1 + 5 + 2, `write controls found: ${count}`)
  for (let i = 0; i < count; i += 1) {
    assert.equal(await controls.nth(i).isDisabled(), true, `control ${i} enabled`)
    assert.equal(await controls.nth(i).getAttribute('title'), READONLY_TITLE)
  }
  for (let i = 0; i < count; i += 1) await controls.nth(i).click({ force: true, timeout: 2000 }).catch(() => undefined)
  assert.equal(await drawer(p).count(), 0, 'disabled click leaked into a row click')
  assert.ok((await p.locator('main').innerText()).includes('当前账号对本页只有查看权限，写操作已禁用'))
  await rowOf(p, '重点渠道 A').locator('button:has-text("配置")').click()
  const save = p.locator('section[role="dialog"] button:has-text("保存")')
  assert.equal(await save.isDisabled(), true)
  assert.equal(await save.getAttribute('title'), READONLY_TITLE)
  await shot(p, 'channel-balance-readonly')
  await p.locator('section[role="dialog"] button:has-text("取消")').click()
  assert.deepEqual(ro.state.requests.filter((item) => item.method !== 'GET'), [])

  // 没有数据轮询：静置 16 秒只重算「N秒前」，不重新请求列表（旧页同样只有 15 秒的时间重算）。
  const lists = listRequests(ro.state).length
  const agoBefore = await p.locator('button[title="只读权限，无法操作"]', { hasText: '·' }).innerText()
  const checkedBefore = await rowOf(p, 'RPA 渠道 E').locator('td:nth-child(8)').innerText()
  await delay(16000)
  assert.equal(listRequests(ro.state).length, lists, 'page polled the list')
  const agoAfter = await p.locator('button[title="只读权限，无法操作"]', { hasText: '·' }).innerText()
  const checkedAfter = await rowOf(p, 'RPA 渠道 E').locator('td:nth-child(8)').innerText()
  assert.notEqual(agoAfter, agoBefore, 'refresh-ago text not updated')
  assert.notEqual(checkedAfter, checkedBefore, '最近检查 not updated')
  assert.deepEqual(ro.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await ro.context.close()
  return `${count} 个写控件禁用 · ${agoBefore.replace(/\s+/g, ' ')} → ${agoAfter.replace(/\s+/g, ' ')} · 最近检查 ${checkedBefore} → ${checkedAfter}`
})

// ---------- 390px 移动端 ----------
await check('AC-10 390px：顶部分段导航、卡片列表、排序下拉、趋势抽屉、无横向溢出、切到用户余额', async () => {
  const mobile = await openPage({ viewport: viewports.mobile })
  const p = mobile.page
  const tabs = p.locator('[role="tablist"][aria-label="切换页面"] [role="tab"]')
  assert.deepEqual(await tabs.allInnerTexts(), ['渠道余额', '用户余额'])
  assert.equal(await tabs.first().getAttribute('aria-selected'), 'true')
  assert.equal(await p.locator('main table').count(), 0, 'table should render as cards')
  const main = await p.locator('main').innerText()
  for (const part of ['重点渠道 A', '$12.50', '当前余额', '⚠ 低于阈值', '🔕 静默', '配置']) assert.ok(main.includes(part), `card missing ${part}`)
  const colors=await p.locator('main [data-balance-tone]').evaluateAll(nodes=>nodes.map(el=>({text:el.textContent,tone:el.dataset.balanceTone,color:getComputedStyle(el).color,fill:getComputedStyle(el).webkitTextFillColor})))
  for(const [text,tone,color] of [['$12.50','bad','rgb(225, 29, 72)'],['$820.40','good','rgb(5, 150, 105)'],['$-12.34','bad','rgb(225, 29, 72)']]){
    const value=colors.find(x=>x.text===text)
    assert.ok(value,`balance ${text} not found`)
    assert.equal(value.tone,tone);assert.equal(value.color,color);assert.equal(value.fill,color)
  }
  await p.locator('main button:has-text("详情")').first().click()
  const fold = await p.locator('main dl').first().innerText()
  for (const part of ['阈值', '今日消耗', '近7日', '本月', '累计', '最近检查']) assert.ok(fold.includes(part), `fold missing ${part}`)
  let overflow = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  assert.ok(overflow <= 0, `horizontal overflow ${overflow}px`)
  await shot(p, 'channel-balance-mobile', { fullPage: true })

  await p.selectOption('select[aria-label="排序"]', 'checked')
  const titles = await p.locator('main .divide-y > div button[aria-haspopup="dialog"]').allInnerTexts()
  assert.deepEqual(titles, ['重点渠道 A', 'RPA 渠道 D', '渠道 C', '渠道 B', 'RPA 渠道 E'])

  await p.locator('main button[aria-haspopup="dialog"]', { hasText: '重点渠道 A' }).click()
  const panel = drawer(p)
  await panel.locator('svg[aria-label="余额与日消耗趋势"]').waitFor()
  const inner = await panel.evaluate((element) => element.lastElementChild.scrollWidth - element.lastElementChild.clientWidth)
  assert.ok(inner <= 0, `drawer overflow ${inner}px`)
  overflow = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  assert.ok(overflow <= 0, `horizontal overflow with drawer ${overflow}px`)
  await shot(p, 'channel-balance-mobile-trend')
  await panel.locator('button[aria-label="关闭"]').click()

  await tabs.nth(1).click()
  await p.waitForSelector('h1:has-text("用户余额监控")')
  assert.equal(decodeURIComponent(new URL(p.url()).hash.slice(1)), '/f/userbalance/')
  assert.deepEqual(mobile.state.requests.filter((item) => item.method !== 'GET'), [])
  assert.deepEqual(mobile.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await mobile.context.close()
})

// ---------- 冒烟：读接口透传到数据副本，写请求一律拦下 ----------
await check('冒烟：数据副本的真实站点列表与趋势可显示，没有任何写请求离开浏览器', async () => {
  const live = await openPage({ passThroughReads: true })
  const p = live.page
  const apiCount = await p.evaluate(async () => {
    const response = await fetch('/f/datasource/api/upstream/targets?view=monitor')
    return ((await response.json()).targets ?? []).length
  })
  await p.waitForFunction((count) => document.querySelectorAll('main table tbody tr').length === count, apiCount)
  await shot(p, 'channel-balance-live-pc')
  await p.locator('main table tbody tr').first().locator('td:nth-child(3)').click()
  await drawer(p).waitFor()
  await p.waitForFunction(() => {
    const value = document.querySelector('section[role="dialog"]')?.textContent ?? ''
    return !value.includes('加载中…')
  })
  const trendText = await drawer(p).innerText()
  assert.ok(!trendText.includes('趋势加载失败'), 'trend failed on the data copy')
  await shot(p, 'channel-balance-live-trend')
  assert.equal(live.state.requests.filter((item) => /\/trend$/.test(item.path)).length, 1)
  assert.deepEqual(live.state.requests.filter((item) => item.method !== 'GET'), [])
  assert.deepEqual(live.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await live.context.close()
  return `${apiCount} 个站点已渲染`
})

await browser.close()
process.exitCode = await writeResults('channel-balance')
