// 延迟预警原生页验收（T-03）：AC-3/4/6/7/8/10/13/14/16 与钉钉深链 ?event=<id>。
// 页面接口全部拦截并返回模拟数据（fixtures-latmon.mjs），写请求只记录，不落库也不访问主站。
// 旧地址 /f/latmon/ 的重定向（AC-5）由 internal/feature/latmon/mount_test.go 覆盖：
// 被测后端可能仍是旧二进制，这里直接打开外壳地址 /app/#%2Ff%2Flatmon%2F。
import assert from 'node:assert/strict'
import { baseURL, check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'
import { delay, json, overrideNavLevel, text } from './fixtures.mjs'
import { latmon as fx } from './fixtures-latmon.mjs'

const APP_ROUTE = `/app/#${encodeURIComponent('/f/latmon/')}`
const READONLY_TITLE = '只读权限，无法操作'
const credentials = await readAdminCredentials()
const browser = await launch()

function mockLatmon(page) {
  const state = { requests: [], unmocked: [], failEventsNext: false, forbid: false, writeDelay: 0, config: { ...fx.config } }
  async function handle(route) {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname.replace(/^\/f\/latmon\/api/, '')
    state.requests.push({ method: request.method(), path, query: url.search, params: Object.fromEntries(url.searchParams), body: request.postData() })
    if (request.method() === 'GET') {
      if (path === '/stations') return json(route, fx.stations)
      if (path === '/config') return json(route, state.config)
      if (path === '/overview') return json(route, fx.overview)
      if (path === '/events') {
        if (state.failEventsNext) {
          state.failEventsNext = false
          return json(route, { error: '上游超时' }, 500)
        }
        return json(route, fx.events(url.searchParams))
      }
      const samples = path.match(/^\/events\/(\d+)\/samples$/)
      if (samples) return json(route, fx.samples(Number(samples[1]), url.searchParams, state.config.window_sec))
      state.unmocked.push(`${request.method()} ${path}`)
      return json(route, { error: `未模拟的接口 ${path}` }, 404)
    }
    await delay(state.writeDelay)
    if (state.forbid) return text(route, 'forbidden', 403)
    if (request.method() === 'PUT' && path === '/config') {
      const body = JSON.parse(request.postData() || '{}')
      // 与 ValidateConfig 同口径的一条校验，用来验证后端报错原文显示在弹窗内。
      if (body.ratio_pct > 100) return json(route, { error: '命中占比需在 1..100 之间' }, 400)
      state.config = { ...state.config, ...body }
    }
    return json(route, { ok: true })
  }
  void page.route('**/f/latmon/api/**', (route) => handle(route).catch(() => undefined))
  return state
}

async function openLatmon(viewport = viewports.pc, { readonly = false } = {}) {
  const session = await newPage(browser, viewport)
  if (readonly) await overrideNavLevel(session.page, ['latmon'], 'read')
  const state = mockLatmon(session.page)
  await login(session.page, credentials, APP_ROUTE)
  await session.page.waitForSelector('h1:has-text("延迟预警")')
  await session.page.waitForFunction(() => document.querySelector('main')?.textContent?.includes('共 2 条 · 第 1 / 1 页'))
  await session.page.waitForFunction(() => document.querySelector('main')?.textContent?.includes('近 5 分钟内'))
  return { ...session, state }
}

async function until(condition, timeout = 5000) {
  const started = Date.now()
  while (Date.now() - started < timeout) {
    const value = await condition()
    if (value) return value
    await delay(50)
  }
  throw new Error('等待条件超时')
}

const mainHas = (page, value) => page.waitForFunction((needle) => document.querySelector('main')?.textContent?.includes(needle), value)
const eventRequests = (state) => state.requests.filter((item) => item.method === 'GET' && item.path === '/events')
const lastEvents = (state) => eventRequests(state).at(-1)
const countOf = (state, path) => state.requests.filter((item) => item.method === 'GET' && item.path === path).length
const samplesRequests = (state, id) => state.requests.filter((item) => item.path === `/events/${id}/samples`)
const writes = (state) => state.requests.filter((item) => item.method !== 'GET')
const rowText = (page) => page.locator('main table tbody tr').allInnerTexts()
const row = (page, id) => page.locator('main table tbody tr').filter({ has: page.locator('td:first-child', { hasText: new RegExp(`^${id}$`) }) })
const statusTab = (page, label) => page.locator('[role="tablist"][aria-label="事件状态"] [role="tab"]').filter({ hasText: new RegExp(`^${label}$`) })
const toast = (page, value) => page.locator('[role="status"]', { hasText: value })
// 同文案的上一条提示可能还没消失（2.2 秒），先等它消失再执行动作，避免把旧提示当成新结果。
async function expectToast(page, value, action) {
  await toast(page, value).waitFor({ state: 'detached', timeout: 5000 })
  await action()
  await toast(page, value).waitFor({ timeout: 5000 })
}
const flat = (value) => value.replace(/\s+/g, ' ').trim()

// 浏览器本地时区的 YYYY-MM-DD HH:mm:ss，与页面 formatTime 同口径。
const localTime = (page, seconds) =>
  page.evaluate((sec) => {
    const date = new Date(sec * 1000)
    const pad = (value) => String(value).padStart(2, '0')
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
  }, seconds)

// 取某个工具类在页面里的实际颜色，避免在脚本里写死色值。
const classColor = (page, className, property = 'color') =>
  page.evaluate(
    ([name, prop]) => {
      const probe = document.createElement('span')
      probe.className = name
      document.body.append(probe)
      const value = getComputedStyle(probe)[prop]
      probe.remove()
      return value
    },
    [className, property],
  )

const pc = await openLatmon()
const { page, state } = pc

await check('AC-3 原生渲染，内容区没有 iframe，侧栏高亮延迟预警', async () => {
  const url = new URL(page.url())
  assert.equal(url.pathname, '/app/')
  assert.equal(decodeURIComponent(url.hash.slice(1)), '/f/latmon/')
  assert.equal(await page.locator('main iframe').count(), 0)
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '延迟预警')
  return url.hash
})

await check('AC-4 首屏请求：事件默认未处理、第 1 页、每页 20 条；KPI/规则/站点不带参数', async () => {
  const first = eventRequests(state)[0]
  assert.ok(first, 'events not requested')
  assert.equal(first.query, '?status=unhandled&page=1&page_size=20')
  for (const path of ['/overview', '/config', '/stations']) {
    const request = state.requests.find((item) => item.path === path)
    assert.ok(request, `${path} not requested`)
    assert.equal(request.query, '', `${path} query`)
  }
  return first.query
})

await check('AC-4 页头副标题、KPI 五卡与判定规则摘要', async () => {
  const header = flat(await page.locator('main header p').first().innerText())
  assert.equal(header, '主站调用延迟监测 · 定时拉主站 type=2 消费日志，按 渠道 + 模型 统计窗口内延迟超标占比，越线则合并为延迟事件。流式取首字延迟（frt），非流式取请求耗时（use_time）')
  const kpis = (await page.locator('main .kpi').allInnerTexts()).map(flat)
  assert.deepEqual(kpis, [
    '未处理事件 2 仍在累加新超标样本',
    '今日新增事件 3 今日零点起新建',
    '累计超标调用 57 未处理事件命中样本数',
    '最大延迟 125.0s 未处理事件峰值',
    '受影响用户 9 未处理事件跨事件去重',
  ])
  const red = await classColor(page, 'text-rose-600')
  const values = page.locator('main .kpi .num')
  assert.equal(await values.nth(0).evaluate((el) => getComputedStyle(el).color), red, '未处理事件应为红色')
  assert.equal(await values.nth(3).evaluate((el) => getComputedStyle(el).color), red, '最大延迟应为红色')
  assert.notEqual(await values.nth(1).evaluate((el) => getComputedStyle(el).color), red)
  const main = flat(await page.locator('main').innerText())
  assert.ok(main.includes('判定规则 近 5 分钟内，同一渠道+模型的调用中延迟 ≥ 30.0s 的占比 超过 20% 即建事件（窗口内至少 5 次调用才判定，每 60 秒检查一次） 修改规则'), 'rule summary')
})

await check('AC-4 事件表：表头、字段格式、颜色分档、操作按钮与分页', async () => {
  const headers = (await page.locator('main table thead th').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(headers, ['ID', '主站', '渠道', '模型', '近5 分钟超标占比', '延迟(最大/平均)', '命中构成', '累计/令牌', '最近触发', '状态', '处置说明', '操作'])
  const rows = await rowText(page)
  assert.equal(rows.length, 2)
  assert.ok(rows[0].startsWith('12') && rows[1].startsWith('11'), 'server order kept')
  const cells = (await row(page, 12).locator('td').allInnerTexts()).map(flat)
  const time12 = await localTime(page, fx.eventById(12).last_seen)
  assert.deepEqual(cells, ['12', 'main1', 'ch-openai-7 #7', 'gpt-4o', '62% 62/100', '125.0s / 48.0s', '流式首字 30 非流式耗时 10', '40 次 / 5 个', time12, '未处理', '', '样本 处置'])
  const ratioColor = (id) => row(page, id).locator('td:nth-child(5) span span').first().evaluate((el) => getComputedStyle(el).color)
  assert.equal(await ratioColor(12), await classColor(page, 'text-rose-600'), '≥50% 红')
  assert.equal(await ratioColor(11), await classColor(page, 'text-amber-600'), '≥30% 橙')
  const main = flat(await page.locator('main').innerText())
  assert.ok(main.includes('共 2 条 · 第 1 / 1 页'), 'pager text')
  assert.ok(!main.includes('延迟事件 共 2 条'), '表头不再显示当前页行数（第 10 节 #10）')
  assert.equal(await page.locator('main button:has-text("上一页")').isDisabled(), true)
  assert.equal(await page.locator('main button:has-text("下一页")').isDisabled(), true)
  await shot(page, 'latmon-pc')
  return cells.join(' | ')
})

await check('AC-4 状态分段：「全部」不带 status、回到第 1 页；翻页带页码；已处理/不需要处理', async () => {
  await statusTab(page, '全部').click()
  await mainHas(page, '共 45 条 · 第 1 / 3 页')
  assert.equal(lastEvents(state).query, '?page=1&page_size=20')
  assert.equal((await rowText(page)).length, 20)
  assert.deepEqual((await row(page, 8).locator('td').allInnerTexts()).map(flat).slice(1), [
    'main2',
    '#3',
    'deepseek-chat',
    '25% 5/20',
    '950ms / -',
    '非流式耗时 5',
    '5 次 / 1 个',
    await localTime(page, fx.eventById(8).last_seen),
    '已处理',
    '已切换备用渠道',
    '样本 改回未处理',
  ])
  const ignored = (await row(page, 5).locator('td').allInnerTexts()).map(flat)
  assert.equal(ignored[6], '-', 'composition dash')
  assert.equal(ignored[9], '不需要处理')
  assert.equal(await row(page, 12).locator('td:nth-child(5) span span').first().evaluate((el) => getComputedStyle(el).color), await classColor(page, 'text-rose-600'))
  assert.equal(await row(page, 5).locator('td:nth-child(5) span span').first().evaluate((el) => getComputedStyle(el).color), await classColor(page, 'text-slate-500'), '<30% 灰')
  await page.locator('main button:has-text("下一页")').click()
  await mainHas(page, '共 45 条 · 第 2 / 3 页')
  assert.equal(lastEvents(state).query, '?page=2&page_size=20')
  await page.locator('main button:has-text("下一页")').click()
  await mainHas(page, '共 45 条 · 第 3 / 3 页')
  assert.equal((await rowText(page)).length, 5)
  assert.equal(await page.locator('main button:has-text("下一页")').isDisabled(), true, 'next disabled at last page')
  await page.locator('main button:has-text("上一页")').click()
  await mainHas(page, '共 45 条 · 第 2 / 3 页')
  await statusTab(page, '已处理').click()
  await mainHas(page, '共 22 条 · 第 1 / 2 页')
  assert.equal(lastEvents(state).query, '?status=handled&page=1&page_size=20')
  await statusTab(page, '不需要处理').click()
  await mainHas(page, '共 21 条 · 第 1 / 2 页')
  assert.equal(lastEvents(state).query, '?status=ignored&page=1&page_size=20')
  await statusTab(page, '未处理').click()
  await mainHas(page, '共 2 条 · 第 1 / 1 页')
  assert.equal(lastEvents(state).query, '?status=unhandled&page=1&page_size=20')
})

await check('AC-4 筛选：改输入不发请求，点「查询」按旧页参数顺序带全部条件并回到第 1 页', async () => {
  const before = eventRequests(state).length
  const [startValue, endValue, startSec, endSec] = await page.evaluate(() => {
    const pad = (value) => String(value).padStart(2, '0')
    const format = (date) => `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`
    const start = format(new Date(Date.now() - 3600 * 1000))
    const end = format(new Date(Date.now() + 3600 * 1000))
    return [start, end, Math.floor(new Date(start).getTime() / 1000), Math.floor(new Date(end).getTime() / 1000)]
  })
  assert.deepEqual(await page.locator('label:has-text("主站") select option').allInnerTexts(), ['全部', '中国主站', '海外主站'])
  assert.equal(await page.getAttribute('label:has-text("渠道 ID") input', 'placeholder'), '如 12')
  assert.equal(await page.getAttribute('label:has-text("模型") input', 'placeholder'), '模型名（模糊匹配）')
  assert.equal(await page.getAttribute('label:has-text("最慢超过") input', 'placeholder'), '秒')
  assert.equal(await page.getAttribute('label:has-text("最近触发") input', 'title'), '最近一次触发的起始时间')
  assert.equal(await page.getAttribute('label:has-text("至") input', 'title'), '最近一次触发的结束时间')
  await page.selectOption('label:has-text("主站") select', 'main1')
  await page.fill('label:has-text("渠道 ID") input', '7')
  await page.fill('label:has-text("模型") input', '  gpt  ')
  await page.fill('label:has-text("最慢超过") input', '1.5')
  await page.fill('label:has-text("最近触发") input', startValue)
  await page.fill('label:has-text("至") input', endValue)
  await page.keyboard.press('Enter')
  await delay(400)
  assert.equal(eventRequests(state).length, before, '改输入或回车不应发请求（旧页无回车查询）')
  await page.click('main button:has-text("查询")')
  await until(() => eventRequests(state).length > before)
  assert.equal(lastEvents(state).query, `?status=unhandled&station=main1&channel_id=7&model=gpt&min_latency_ms=1500&start=${startSec}&end=${endSec}&page=1&page_size=20`)
  await mainHas(page, '共 1 条 · 第 1 / 1 页')
  assert.equal((await rowText(page))[0].startsWith('12'), true)
  return lastEvents(state).query
})

await check('AC-4 「×」逐项清空：清空后立即按第 1 页重查，保留其他输入框当前值', async () => {
  assert.equal(await page.locator('button[aria-label="清空输入"]').count(), 2, 'datetime clear buttons')
  const before = eventRequests(state).length
  await page.click('button[aria-label="清空模型名（模糊匹配）"]')
  await until(() => eventRequests(state).length > before)
  const params = lastEvents(state).params
  assert.equal(params.model, undefined)
  assert.equal(params.channel_id, '7')
  assert.equal(params.page, '1')
  assert.equal(await page.inputValue('label:has-text("模型") input'), '')
  assert.equal(await page.locator('button[aria-label="清空模型名（模糊匹配）"]').count(), 0, '× hidden when empty')
})

await check('AC-4 切状态沿用输入框当前值；「重置」清空输入与主站、不动状态', async () => {
  await statusTab(page, '已处理').click()
  await until(() => lastEvents(state).params.status === 'handled')
  const handled = lastEvents(state).params
  assert.equal(handled.station, 'main1')
  assert.equal(handled.channel_id, '7')
  assert.equal(handled.page, '1')
  const before = eventRequests(state).length
  await page.click('main button:has-text("重置")')
  await until(() => eventRequests(state).length > before)
  assert.equal(lastEvents(state).query, '?status=handled&page=1&page_size=20')
  for (const label of ['渠道 ID', '模型', '最慢超过', '最近触发', '至']) assert.equal(await page.inputValue(`label:has-text("${label}") input`), '', label)
  assert.equal(await page.inputValue('label:has-text("主站") select'), '')
  assert.equal(await page.locator('[aria-label="事件状态"] [role="tab"][aria-selected="true"]').innerText(), '已处理')
  await statusTab(page, '未处理').click()
  await mainHas(page, '共 2 条 · 第 1 / 1 页')
})

await check('AC-13 主站切换只改变 station 参数，页面只显示所选站点的数据', async () => {
  const base = lastEvents(state).params
  await page.selectOption('label:has-text("主站") select', 'main2')
  await page.click('main button:has-text("查询")')
  await until(() => lastEvents(state).params.station === 'main2')
  const { station: s2, ...rest2 } = lastEvents(state).params
  assert.deepEqual(rest2, base)
  await mainHas(page, '暂无延迟事件')
  await page.selectOption('label:has-text("主站") select', 'main1')
  await page.click('main button:has-text("查询")')
  await until(() => lastEvents(state).params.station === 'main1')
  const { station: s1, ...rest1 } = lastEvents(state).params
  assert.deepEqual(rest1, base)
  await mainHas(page, '共 2 条 · 第 1 / 1 页')
  await page.selectOption('label:has-text("主站") select', '')
  await page.click('main button:has-text("查询")')
  await until(() => lastEvents(state).params.station === undefined)
  return `${s2} → ${s1}`
})

await check('AC-4 命中样本抽屉：当前窗口、全部、翻页、空态与关闭', async () => {
  await row(page, 12).locator('button:has-text("样本")').click()
  const drawer = page.locator('[role="dialog"][aria-label="事件 #12 的命中样本"]')
  await drawer.waitFor()
  await drawer.locator('text=按时间倒序显示').waitFor()
  assert.equal(samplesRequests(state, 12).at(-1).query, '?scope=window&page=1&page_size=20')
  assert.deepEqual(await drawer.locator('[role="tab"]').allInnerTexts(), ['近5 分钟', '全部'])
  assert.ok(flat(await drawer.innerText()).includes('近5 分钟内共 3 条，按时间倒序显示第 1-3 条'))
  assert.deepEqual(await drawer.locator('thead th').allInnerTexts(), ['时间', '延迟', '类型', '用户', '令牌', '请求 ID'])
  const first = (await drawer.locator('tbody tr').first().locator('td').allInnerTexts()).map(flat)
  const firstSample = fx.samples(12, new URLSearchParams('scope=window&page=1&page_size=20'), 300).items[0]
  assert.deepEqual(first, [await localTime(page, firstSample.created_at), '125.0s', '流式首字', 'alice', 'key-0', 'req-12-0000'])
  const third = (await drawer.locator('tbody tr').nth(2).locator('td').allInnerTexts()).map(flat)
  assert.deepEqual(third.slice(3), ['-', '-', '-'], 'blank user/token/request → -')
  assert.equal(await drawer.locator('button:has-text("下一页")').count(), 0, 'single page hides pager')

  await drawer.locator('[role="tab"]').filter({ hasText: /^全部$/ }).click()
  await drawer.locator('text=全部历史共 37 条，按时间倒序显示第 1-20 条').waitFor()
  assert.equal(samplesRequests(state, 12).at(-1).query, '?scope=all&page=1&page_size=20')
  assert.ok((await drawer.innerText()).includes('第 1 / 2 页'))
  assert.equal(await drawer.locator('button:has-text("上一页")').isDisabled(), true)
  await drawer.locator('button:has-text("下一页")').click()
  await drawer.locator('text=全部历史共 37 条，按时间倒序显示第 21-37 条').waitFor()
  assert.equal(samplesRequests(state, 12).at(-1).query, '?scope=all&page=2&page_size=20')
  assert.equal(await drawer.locator('button:has-text("下一页")').isDisabled(), true)
  const count = samplesRequests(state, 12).length
  await drawer.locator('[role="tab"]').filter({ hasText: /^全部$/ }).click()
  await delay(300)
  assert.equal(samplesRequests(state, 12).length, count, 'clicking current tab must not request')
  await shot(page, 'latmon-samples')

  await page.mouse.click(5, 5)
  await drawer.waitFor({ state: 'detached' })
  await row(page, 12).locator('button:has-text("样本")').click()
  await drawer.locator('text=近5 分钟内共 3 条').waitFor()
  assert.equal(samplesRequests(state, 12).at(-1).query, '?scope=window&page=1&page_size=20', 'reopen resets scope/page')
  await page.keyboard.press('Escape')
  await drawer.waitFor({ state: 'detached' })

  await row(page, 11).locator('button:has-text("样本")').click()
  const empty = page.locator('[role="dialog"][aria-label="事件 #11 的命中样本"]')
  await empty.locator('text=当前窗口内没有超标调用（该事件可能已恢复，切「全部」看历史）').waitFor()
  await empty.locator('[role="tab"]').filter({ hasText: /^全部$/ }).click()
  await empty.locator('text=暂无样本').waitFor()
  await empty.locator('button[aria-label="关闭"]').click()
  await empty.waitFor({ state: 'detached' })
})

await check('钉钉深链：页内 hash 变为 ?event=<id> 时打开该事件样本抽屉', async () => {
  await page.evaluate(() => {
    window.location.hash = encodeURIComponent('/f/latmon/?event=11')
  })
  const drawer = page.locator('[role="dialog"][aria-label="事件 #11 的命中样本"]')
  await drawer.waitFor()
  assert.equal(samplesRequests(state, 11).at(-1).query, '?scope=window&page=1&page_size=20')
  await drawer.locator('button[aria-label="关闭"]').click()
  await drawer.waitFor({ state: 'detached' })
  await page.evaluate(() => {
    window.location.hash = encodeURIComponent('/f/latmon/')
  })
  await page.waitForFunction(() => decodeURIComponent(window.location.hash.slice(1)) === '/f/latmon/')
})

await check('钉钉深链：直接打开 /app/#/f/latmon/?event=12 显示该事件样本，列表仍为默认筛选', async () => {
  const deep = await pc.context.newPage()
  const deepErrors = []
  deep.on('pageerror', (error) => deepErrors.push(String(error)))
  deep.on('console', (message) => {
    if (message.type() === 'error') deepErrors.push(message.text())
  })
  const deepState = mockLatmon(deep)
  await deep.goto(`${baseURL}/app/#${encodeURIComponent('/f/latmon/?event=12')}`)
  const drawer = deep.locator('[role="dialog"][aria-label="事件 #12 的命中样本"]')
  await drawer.waitFor()
  await drawer.locator('text=近5 分钟内共 3 条，按时间倒序显示第 1-3 条').waitFor()
  assert.equal(samplesRequests(deepState, 12)[0].query, '?scope=window&page=1&page_size=20')
  assert.equal(eventRequests(deepState)[0].query, '?status=unhandled&page=1&page_size=20')
  assert.equal(decodeURIComponent(new URL(deep.url()).hash.slice(1)), '/f/latmon/?event=12', 'event 参数保留在地址里')
  assert.equal((await deep.locator('aside button[aria-current="page"]').innerText()).trim(), '延迟预警')
  await shot(deep, 'latmon-deeplink')
  await deep.close()
  assert.deepEqual(deepErrors.filter((item) => !item.includes('Failed to load resource')), [])
})

await check('AC-7 规则表单弹窗：回填、点遮罩与 ESC 不关闭且内容保留、右上角关闭不发请求', async () => {
  await page.click('main button:has-text("修改规则")')
  const dialog = page.locator('[role="dialog"][aria-label="修改判定规则"]')
  await dialog.waitFor()
  const labels = ['延迟阈值', '超标占比门槛', '判定窗口', '轮询周期', '最小样本数']
  const values = []
  for (const label of labels) values.push(await dialog.locator(`label:has-text("${label}") input`).inputValue())
  assert.deepEqual(values, ['30', '20', '5', '60', '5'])
  const body = flat(await dialog.innerText())
  for (const unit of ['秒', '%（严格大于才建事件）', '分钟', '次（窗口内调用不足此数不判定）']) assert.ok(body.includes(unit), unit)
  assert.ok(body.includes('最小样本数是防误报的关键：窗口里只有 1 次调用且刚好超阈值，占比就是 100%，据此报警是纯噪声。改动立即对下一轮判定生效，无需重启。'))
  await dialog.locator('label:has-text("延迟阈值") input').fill('45')
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await dialog.isVisible(), true, 'form dialog closed by overlay/ESC')
  assert.equal(await dialog.locator('label:has-text("延迟阈值") input').inputValue(), '45')
  await shot(page, 'latmon-config-modal')
  await dialog.locator('button[aria-label="关闭"]').click()
  assert.equal(await page.locator('[role="dialog"]').count(), 0)
  assert.equal(writes(state).length, 0)
})

await check('AC-6 改回未处理确认框：遮罩与 ESC 无效、按旧页为非危险样式、取消不发请求', async () => {
  await statusTab(page, '全部').click()
  await mainHas(page, '共 45 条 · 第 1 / 3 页')
  await row(page, 8).locator('button:has-text("改回未处理")').click()
  const confirm = page.locator('[role="alertdialog"]')
  await confirm.waitFor()
  const content = flat(await confirm.innerText())
  assert.ok(content.startsWith('改回未处理'), content)
  assert.ok(content.includes('事件 #8 将重新开始接收新的超标样本，告警收敛也会重置。确认？'))
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await confirm.isVisible(), true, 'confirm closed by overlay/ESC')
  const okBg = await confirm.locator('button:has-text("确认")').evaluate((el) => getComputedStyle(el).backgroundColor)
  assert.equal(okBg, await classColor(page, 'bg-accent', 'backgroundColor'), 'danger:false 时确认键为主色')
  await shot(page, 'latmon-confirm')
  const before = writes(state).length
  await confirm.locator('button:has-text("取消")').click()
  await delay(300)
  assert.equal(writes(state).length, before)
  assert.equal(await page.locator('[role="alertdialog"]').count(), 0)
})

await check('AC-4 改回未处理：确认后 POST reopen（无请求体），提示并刷新 KPI 与列表', async () => {
  const overviewBefore = countOf(state, '/overview')
  const eventsBefore = eventRequests(state).length
  await row(page, 8).locator('button:has-text("改回未处理")').click()
  await expectToast(page, '已改回未处理', () => page.locator('[role="alertdialog"] button:has-text("确认")').click())
  const post = writes(state).at(-1)
  assert.deepEqual([post.method, post.path, post.body], ['POST', '/events/8/reopen', null])
  await until(() => countOf(state, '/overview') > overviewBefore && eventRequests(state).length > eventsBefore)
  assert.equal(lastEvents(state).query, '?page=1&page_size=20', '刷新保持当前筛选')
})

await check('AC-4 处置：默认已处理、必填校验、请求体（去首尾空格）、提示并刷新', async () => {
  await statusTab(page, '未处理').click()
  await mainHas(page, '共 2 条 · 第 1 / 1 页')
  await row(page, 12).locator('button:has-text("处置")').click()
  const dialog = page.locator('[role="dialog"][aria-label="处置事件 #12"]')
  await dialog.waitFor()
  assert.equal(await dialog.locator('label:has-text("已处理") input').isChecked(), true)
  assert.equal(await dialog.locator('textarea').getAttribute('placeholder'), '填写处理方案，或不需要处理的原因（必填）')
  assert.ok((await dialog.innerText()).includes('处置后该事件不再累加新样本；同一渠道模型再次超标会新建独立事件，不带入本次结论。'))
  const before = writes(state).length
  await dialog.locator('textarea').fill('   ')
  await expectToast(page, '请填写处理方案或原因', () => dialog.locator('button:has-text("确认")').click())
  assert.equal(writes(state).length, before, 'blank resolution must not request')
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await dialog.isVisible(), true, 'handle dialog closed by overlay/ESC')
  const overviewBefore = countOf(state, '/overview')
  const eventsBefore = eventRequests(state).length
  await dialog.locator('label:has-text("不需要处理") input').check()
  await dialog.locator('textarea').fill('  压测流量  ')
  await expectToast(page, '已处置', () => dialog.locator('button:has-text("确认")').click())
  const post = writes(state).at(-1)
  assert.equal(post.path, '/events/12/handle')
  assert.deepEqual(JSON.parse(post.body), { status: 'ignored', resolution: '压测流量' })
  assert.equal(await page.locator('[role="dialog"]').count(), 0)
  await until(() => countOf(state, '/overview') > overviewBefore && eventRequests(state).length > eventsBefore)
  return post.body
})

await check('AC-16 处置提交中按钮禁用，连点只发一次', async () => {
  state.writeDelay = 1500
  await row(page, 11).locator('button:has-text("处置")').click()
  const dialog = page.locator('[role="dialog"][aria-label="处置事件 #11"]')
  await dialog.waitFor()
  await dialog.locator('textarea').fill('切换到备用渠道')
  const submit = dialog.locator('footer button').last()
  await toast(page, '已处置').waitFor({ state: 'detached', timeout: 5000 })
  await submit.click()
  await submit.click({ force: true, timeout: 1000 }).catch(() => undefined)
  assert.equal(await submit.isDisabled(), true, 'submit not disabled while pending')
  assert.equal((await submit.innerText()).trim(), '提交中…')
  await toast(page, '已处置').waitFor({ timeout: 5000 })
  const posts = writes(state).filter((item) => item.path === '/events/11/handle')
  assert.equal(posts.length, 1, `POST count ${posts.length}`)
  state.writeDelay = 0
  return posts[0].body
})

await check('AC-16 规则保存提交中按钮禁用，连点只发一次', async () => {
  state.writeDelay = 1500
  await page.click('main button:has-text("修改规则")')
  const dialog = page.locator('[role="dialog"][aria-label="修改判定规则"]')
  await dialog.waitFor()
  const submit = dialog.locator('footer button').last()
  await submit.click()
  await submit.click({ force: true, timeout: 1000 }).catch(() => undefined)
  assert.equal(await submit.isDisabled(), true)
  assert.equal((await submit.innerText()).trim(), '保存中…')
  await toast(page, '规则已保存，下一轮判定生效').waitFor({ timeout: 5000 })
  const puts = writes(state).filter((item) => item.method === 'PUT')
  assert.equal(puts.length, 1, `PUT count ${puts.length}`)
  assert.deepEqual(JSON.parse(puts[0].body), { threshold_ms: 30000, ratio_pct: 20, window_sec: 300, poll_sec: 60, min_samples: 5 })
  state.writeDelay = 0
})

await check('AC-4 修改规则：前端校验、后端报错原文、保存请求体，摘要与占比表头随之刷新，列表与 KPI 不刷新', async () => {
  await page.click('main button:has-text("修改规则")')
  const dialog = page.locator('[role="dialog"][aria-label="修改判定规则"]')
  await dialog.waitFor()
  const field = (label) => dialog.locator(`label:has-text("${label}") input`)
  const save = dialog.locator('footer button').last()
  const putCount = () => writes(state).filter((item) => item.method === 'PUT').length
  const before = putCount()
  await field('延迟阈值').fill('')
  await save.click()
  await dialog.locator('text=所有字段均需填写正整数').waitFor()
  await field('延迟阈值').fill('45')
  await field('超标占比门槛').fill('20.5')
  await save.click()
  await delay(200)
  assert.ok((await dialog.innerText()).includes('所有字段均需填写正整数'))
  await field('超标占比门槛').fill('-3')
  await save.click()
  await delay(200)
  assert.equal(putCount(), before, 'invalid input must not request')
  await field('超标占比门槛').fill('150')
  await save.click()
  await dialog.locator('text=命中占比需在 1..100 之间').waitFor()
  assert.equal(await dialog.isVisible(), true)
  assert.equal(putCount(), before + 1)
  const overviewBefore = countOf(state, '/overview')
  const eventsBefore = eventRequests(state).length
  const configBefore = countOf(state, '/config')
  await field('超标占比门槛').fill('35')
  await field('判定窗口').fill('10')
  await field('轮询周期').fill('120')
  await field('最小样本数').fill('8')
  await expectToast(page, '规则已保存，下一轮判定生效', () => save.click())
  assert.equal(await page.locator('[role="dialog"]').count(), 0)
  assert.deepEqual(JSON.parse(writes(state).at(-1).body), { threshold_ms: 45000, ratio_pct: 35, window_sec: 600, poll_sec: 120, min_samples: 8 })
  await until(() => countOf(state, '/config') > configBefore)
  await mainHas(page, '近 10 分钟内，同一渠道+模型的调用中延迟 ≥ 45.0s 的占比 超过 35% 即建事件（窗口内至少 8 次调用才判定，每 120 秒检查一次）')
  assert.equal((await page.locator('main table thead th').nth(4).innerText()).trim(), '近10 分钟超标占比')
  await delay(300)
  assert.equal(countOf(state, '/overview'), overviewBefore, 'KPI not reloaded by save')
  assert.equal(eventRequests(state).length, eventsBefore, 'list not reloaded by save')
})

await check('AC-4 规则回填不取整：1500ms / 90 秒回填 1.5，原样保存不变', async () => {
  state.config = { ...state.config, threshold_ms: 1500, window_sec: 90 }
  await page.click('button[title="刷新当前页面"]')
  await mainHas(page, '近 90 秒内，同一渠道+模型的调用中延迟 ≥ 1.5s')
  await page.click('main button:has-text("修改规则")')
  const dialog = page.locator('[role="dialog"][aria-label="修改判定规则"]')
  await dialog.waitFor()
  assert.equal(await dialog.locator('label:has-text("延迟阈值") input').inputValue(), '1.5')
  assert.equal(await dialog.locator('label:has-text("判定窗口") input').inputValue(), '1.5')
  await expectToast(page, '规则已保存，下一轮判定生效', () => dialog.locator('footer button').last().click())
  const body = JSON.parse(writes(state).at(-1).body)
  assert.equal(body.threshold_ms, 1500)
  assert.equal(body.window_sec, 90)
})

await check('AC-14 列表请求 500：错误横幅、原数据保留，点「重试」恢复', async () => {
  const before = await rowText(page)
  assert.ok(before.length > 0)
  state.failEventsNext = true
  await page.click('main button:has-text("查询")')
  await page.locator('[role="alert"]', { hasText: '加载失败：上游超时' }).waitFor()
  assert.deepEqual(await rowText(page), before, 'rows cleared on error')
  await shot(page, 'latmon-list-error')
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.locator('[role="alert"]').waitFor({ state: 'detached' })
  assert.deepEqual(await rowText(page), before)
})

await check('AC-14 写请求 403：提示可读原因，弹窗保持打开、内容与列表不变', async () => {
  state.forbid = true
  const before = await rowText(page)
  await row(page, 12).locator('button:has-text("处置")').click()
  const dialog = page.locator('[role="dialog"][aria-label="处置事件 #12"]')
  await dialog.waitFor()
  await dialog.locator('textarea').fill('无权限测试')
  await expectToast(page, '处置失败：当前账号没有执行该操作的权限（403）', () => dialog.locator('button:has-text("确认")').click())
  assert.equal(await dialog.isVisible(), true)
  assert.equal(await dialog.locator('textarea').inputValue(), '无权限测试')
  assert.deepEqual(await rowText(page), before)
  await dialog.locator('button:has-text("取消")').click()
  await statusTab(page, '全部').click()
  await mainHas(page, '共 45 条 · 第 1 / 3 页')
  await row(page, 8).locator('button:has-text("改回未处理")').click()
  await expectToast(page, '操作失败：当前账号没有执行该操作的权限（403）', () => page.locator('[role="alertdialog"] button:has-text("确认")').click())
  state.forbid = false
  await statusTab(page, '未处理').click()
  await mainHas(page, '共 2 条 · 第 1 / 1 页')
})

await check('控制台无脚本错误、没有未模拟的接口请求', async () => {
  assert.deepEqual(pc.errors.filter((item) => !item.includes('Failed to load resource')), [])
  assert.deepEqual(state.unmocked, [])
})
await pc.context.close()

await check('AC-8 只读账号：写控件全部禁用并带提示，样本仍可查看', async () => {
  const ro = await openLatmon(viewports.pc, { readonly: true })
  const p = ro.page
  await statusTab(p, '全部').click()
  await mainHas(p, '共 45 条 · 第 1 / 3 页')
  const buttons = p.locator('main button').filter({ hasText: /^(修改规则|处置|改回未处理)$/ })
  const count = await buttons.count()
  assert.ok(count >= 3, `only ${count} write controls`)
  for (let i = 0; i < count; i += 1) {
    assert.equal(await buttons.nth(i).isDisabled(), true, `button ${i} enabled`)
    assert.equal(await buttons.nth(i).getAttribute('title'), READONLY_TITLE)
  }
  assert.ok((await p.locator('main').innerText()).includes('当前账号对本页只有查看权限，写操作已禁用'))
  const samples = p.locator('main button').filter({ hasText: /^样本$/ })
  assert.equal(await samples.first().isDisabled(), false)
  await samples.first().click()
  await p.locator('[role="dialog"]').waitFor()
  await p.keyboard.press('Escape')
  assert.equal(writes(ro.state).length, 0)
  await shot(p, 'latmon-readonly')
  assert.deepEqual(ro.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await ro.context.close()
  return `${count} write controls disabled`
})

await check('AC-10 390px：分段入口、卡片列表、操作可见、抽屉与弹窗不溢出', async () => {
  const mobile = await openLatmon(viewports.mobile)
  const p = mobile.page
  assert.equal(await p.locator('main table').count(), 0, 'table should render as cards')
  const subnav = p.locator('[role="tablist"][aria-label="切换页面"]')
  assert.deepEqual(await subnav.locator('[role="tab"]').allInnerTexts(), ['报错监控', '延迟预警'])
  assert.equal(await subnav.locator('[role="tab"][aria-selected="true"]').innerText(), '延迟预警')
  const overflow = () => p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  assert.ok((await overflow()) <= 0, `horizontal overflow ${await overflow()}px`)
  assert.ok(await p.locator('main button:has-text("样本")').first().isVisible(), 'row actions visible on card')
  assert.ok(await p.locator('main button:has-text("处置")').first().isVisible())
  // 规则加载后「修改规则」由禁用变可用，按钮有 150ms 透明度过渡，等过渡结束再截图。
  await p.waitForTimeout(300)
  await shot(p, 'latmon-mobile')
  await p.locator('main button:has-text("详情")').first().click()
  const fold = flat(await p.locator('main dl').first().innerText())
  for (const part of ['主站 main1', '渠道 ch-openai-7 #7', '近5 分钟超标占比 62% 62/100', '命中构成 流式首字 30 非流式耗时 10', '累计/令牌 40 次 / 5 个', '状态 未处理', '处置说明']) {
    assert.ok(fold.includes(part), `fold missing ${part}: ${fold}`)
  }
  assert.ok((await overflow()) <= 0, `overflow after expand ${await overflow()}px`)
  await shot(p, 'latmon-mobile-full', { fullPage: true })
  await p.locator('main button:has-text("样本")').first().click()
  const drawer = p.locator('[role="dialog"][aria-label="事件 #12 的命中样本"]')
  await drawer.locator('text=近5 分钟内共 3 条').waitFor()
  const box = await drawer.boundingBox()
  assert.ok(box && box.width <= 390 && box.x >= 0, `drawer box ${JSON.stringify(box)}`)
  assert.ok((await overflow()) <= 0)
  await shot(p, 'latmon-mobile-samples')
  await drawer.locator('button[aria-label="关闭"]').click()
  await p.locator('main button:has-text("修改规则")').click()
  const dialog = p.locator('[role="dialog"][aria-label="修改判定规则"]')
  await dialog.waitFor()
  const dialogBox = await dialog.boundingBox()
  assert.ok(dialogBox && dialogBox.x >= 0 && dialogBox.x + dialogBox.width <= 390, `dialog box ${JSON.stringify(dialogBox)}`)
  await shot(p, 'latmon-mobile-config')
  await dialog.locator('button[aria-label="关闭"]').click()
  assert.deepEqual(mobile.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await mobile.context.close()
})

await browser.close()
process.exitCode = await writeResults('latmon')
