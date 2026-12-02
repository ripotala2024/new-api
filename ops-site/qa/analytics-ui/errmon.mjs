// 报错监控原生页验收（T-04）：列表、事件详情、日志抽屉。
// 覆盖 AC-3/4/6/7/8/10/13/14/16 与事件详情深链（AC-5 的浏览器部分；重定向本身由 Go 测试覆盖）。
// /f/errmon/api、/f/logaggr/api、/f/latmon/api 全部拦截并返回模拟数据，写请求只记录，不落库也不访问主站。
import assert from 'node:assert/strict'
import { baseURL, check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'
import { delay, json, overrideNavLevel, text } from './fixtures.mjs'
import { errmon as fx } from './fixtures-errmon.mjs'

const LIST_RETURN = '/app/#%2Ff%2Ferrmon%2F'
const detailURL = (id) => `${baseURL}/app/#${encodeURIComponent(`/f/errmon/detail?event=${id}`)}`

const credentials = await readAdminCredentials()
const browser = await launch()

// 浏览器上下文固定 Asia/Shanghai（lib.mjs newPage），期望的时间文案按同一时区格式化。
const clock = new Intl.DateTimeFormat('en-CA', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
function timeParts(sec) {
  return Object.fromEntries(clock.formatToParts(new Date(sec * 1000)).map((part) => [part.type, part.value]))
}
function fmtShort(sec) {
  const p = timeParts(sec)
  return `${p.month}-${p.day} ${p.hour}:${p.minute}:${p.second}`
}
function fmtTime(sec) {
  return `${timeParts(sec).year}-${fmtShort(sec)}`
}

// 文本比对去掉全部空白：innerText 在 flex 子项之间是否插入换行因布局而异。
const squash = (value) => String(value).replace(/\s+/g, '')
function assertHas(haystack, needles, label = '') {
  const flat = squash(haystack)
  for (const needle of needles) assert.ok(flat.includes(squash(needle)), `${label} missing「${needle}」`)
}
function assertLacks(haystack, needles, label = '') {
  const flat = squash(haystack)
  for (const needle of needles) assert.ok(!flat.includes(squash(needle)), `${label} unexpected「${needle}」`)
}

async function until(fn, message, timeout = 6000) {
  const started = Date.now()
  for (;;) {
    const value = await fn()
    if (value) return value
    if (Date.now() - started > timeout) throw new Error(message)
    await delay(50)
  }
}

// 页面已取消的请求（React StrictMode 开发态挂载两次、抽屉关闭）也会进到这里，fulfill 失败时忽略。
const settle = (promise) => promise.catch(() => undefined)

async function mockErrmon(page) {
  const state = { requests: [], failEvents: 0, forbid: false, writeDelay: 0, traceDelay: {} }
  const record = (request) => {
    const url = new URL(request.url())
    const entry = { method: request.method(), path: url.pathname, params: Object.fromEntries(url.searchParams), body: request.postData() }
    state.requests.push(entry)
    return entry
  }
  await page.route('**/f/errmon/api/**', async (route) => {
    const entry = record(route.request())
    const path = entry.path.replace(/^\/f\/errmon\/api/, '')
    const params = entry.params
    if (entry.method !== 'GET') {
      await delay(state.writeDelay)
      if (state.forbid) return settle(text(route, 'forbidden', 403))
      return settle(json(route, { ok: true }))
    }
    if (path === '/stations') return settle(json(route, fx.stations))
    if (path === '/overview') return settle(json(route, fx.overview(params.station ?? '')))
    if (path === '/currency') return settle(json(route, fx.currency))
    if (path === '/events') {
      if (state.failEvents > 0) {
        state.failEvents -= 1
        return settle(json(route, { error: '上游超时' }, 500))
      }
      return settle(json(route, fx.events(params)))
    }
    let match = path.match(/^\/events\/(\d+)$/)
    if (match) {
      const ev = fx.event(Number(match[1]))
      return settle(ev ? json(route, ev) : json(route, { error: '事件不存在' }, 404))
    }
    match = path.match(/^\/events\/(\d+)\/logs\/(\d+)$/)
    if (match) {
      const row = fx.log(Number(match[1]), Number(match[2]))
      return settle(row ? json(route, row) : json(route, { error: '日志不存在' }, 404))
    }
    match = path.match(/^\/events\/(\d+)\/(logs|users|calls|channels)$/)
    if (match) return settle(json(route, fx.sub(Number(match[1]), match[2], params)))
    return settle(json(route, { error: `not mocked: ${path}` }, 404))
  })
  await page.route('**/f/logaggr/api/**', async (route) => {
    const entry = record(route.request())
    if (!entry.path.endsWith('/api/trace')) return settle(json(route, { error: 'not mocked' }, 404))
    await delay(state.traceDelay[entry.params.id] ?? 0)
    return settle(json(route, fx.trace(entry.params)))
  })
  await page.route('**/f/latmon/api/**', async (route) => {
    record(route.request())
    return settle(json(route, { items: [], total: 0, page: 1, page_size: 50, stations: [] }))
  })
  return state
}

const byPath = (path, method = 'GET') => (item) => item.method === method && item.path === path
const isEvents = byPath('/f/errmon/api/events')
const isOverview = byPath('/f/errmon/api/overview')
const isTrace = byPath('/f/logaggr/api/trace')
const count = (state, filter) => state.requests.filter(filter).length
const last = (state, filter) => state.requests.filter(filter).at(-1)

// 执行操作并等到新的匹配请求出现，返回最后一个。
async function expectRequest(state, filter, action, message = 'expected request not issued') {
  const before = count(state, filter)
  await action()
  await until(() => count(state, filter) > before, message)
  return last(state, filter)
}

async function openList(viewport = viewports.pc, { readonly = false } = {}) {
  const session = await newPage(browser, viewport)
  if (readonly) await overrideNavLevel(session.page, ['errmon'], 'read')
  const state = await mockErrmon(session.page)
  await login(session.page, credentials, LIST_RETURN)
  await session.page.waitForSelector('h1:has-text("报错监控")')
  await session.page.waitForSelector('article[data-event="101"]')
  return { ...session, state }
}

const card = (page, id) => page.locator(`article[data-event="${id}"]`)
const statusTab = (page, name) => page.getByRole('tablist', { name: '事件状态' }).getByRole('tab', { name, exact: true })
const detailTab = (page, name) => page.getByRole('tablist', { name: '事件视角' }).getByRole('tab', { name, exact: true })
const tabPanel = (page, name) => page.locator(`[role="tabpanel"][aria-label="${name}"]`)
const codeInput = (page) => page.locator('input[placeholder="如 502"]')
const requestInput = (page) => page.locator('input[placeholder="请求 ID / 上游请求 ID，定位所属事件"]')
const startInput = (page) => page.locator('input[title="最近一次触发的起始时间"]')
const endInput = (page) => page.locator('input[title="最近一次触发的结束时间"]')
const routePath = (page) => page.evaluate(() => decodeURIComponent(window.location.hash.slice(1)))
const overflowOf = (page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)

async function waitToast(page, needle) {
  await page.waitForFunction((value) => [...document.querySelectorAll('[role="status"]')].some((el) => el.textContent?.includes(value)), needle)
  return page.locator('[role="status"]').last().innerText()
}

async function openDetailFromList(page, id) {
  await card(page, id).locator('button:has-text("查看详情")').click()
  await page.waitForSelector('text=影响范围统计')
}

async function backToList(page) {
  await page.locator('main button:has-text("返回报错列表")').click()
  await page.waitForSelector('article[data-event="101"]')
}

const pc = await openList()
const { page, state } = pc

// ---------- 列表页 ----------

await check('AC-3 原生渲染，内容区没有 iframe', async () => {
  assert.equal(new URL(page.url()).pathname, '/app/')
  assert.equal(await routePath(page), '/f/errmon/')
  assert.equal(await page.locator('main iframe').count(), 0)
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '报错监控')
})

await check('AC-4 加载顺序与默认列表参数（p=1、page_size=20、status=unhandled）', async () => {
  await until(() => count(state, isOverview) > 0, 'overview not requested')
  const errmonCalls = state.requests.filter((item) => item.path.startsWith('/f/errmon/api/'))
  const firstStations = errmonCalls.findIndex(byPath('/f/errmon/api/stations'))
  const firstEvents = errmonCalls.findIndex(isEvents)
  const firstOverview = errmonCalls.findIndex(isOverview)
  assert.ok(firstStations === 0 && firstStations < firstEvents && firstEvents < firstOverview, `order stations=${firstStations} events=${firstEvents} overview=${firstOverview}`)
  assert.deepEqual(errmonCalls[firstEvents].params, { p: '1', page_size: '20', status: 'unhandled' })
  assert.deepEqual(errmonCalls[firstOverview].params, {})
  assert.equal(await statusTab(page, '未处理').getAttribute('aria-selected'), 'true')
  return JSON.stringify(errmonCalls[firstEvents].params)
})

await check('AC-4 页说明与 KPI 四格', async () => {
  await page.waitForFunction(() => !document.querySelector('.kpi .num')?.textContent?.startsWith('-'))
  assertHas(await page.locator('main header').first().innerText(), [
    '业务站报错日志本地归集 · 每分钟拉各业务站 type=5 错误日志，按 站点 + 渠道 + 模型 + 状态码 合并为报错事件；跨站链路实时查主站，不落本地表',
  ])
  const kpis = (await page.locator('.kpi').allInnerTexts()).map(squash)
  assert.deepEqual(kpis, [
    squash('未处理事件 5 仍在接收新报错日志'),
    squash('今日新增事件 2 今日零点起新建'),
    squash('影响调用次数 17 未处理事件去重请求数'),
    squash('受影响用户 / 令牌 4 / 6 未处理事件跨事件去重'),
  ])
  const unhandledColor = await page.locator('.kpi .num').first().evaluate((el) => getComputedStyle(el).color)
  assert.equal(unhandledColor, 'oklch(0.586 0.253 17.585)', 'unhandled KPI should be red')
})

await check('AC-4 事件卡片字段与文案', async () => {
  const ev = fx.event(101)
  const first = await card(page, 101).innerText()
  assertHas(
    first,
    [
      'claude-pool',
      '(#12)',
      'biz1',
      '未处理',
      '影响 3 个用户',
      '事件ID 101',
      '影响调用 9',
      '累计报错 37',
      '请求ID req-aaa-111',
      '上游 up-bbb-222',
      '等 9 个请求',
      '触发用户 alice · prod-key',
      '影响令牌 4 个',
      '请求模型 claude-opus-4-8',
      '影响用户 3 个',
      '502',
      ev.first_content,
      `首次 ${fmtShort(ev.first_seen)}`,
      `最近 ${fmtShort(ev.last_seen)}`,
      '未处置',
      '处理',
      '查看详情',
    ],
    'card 101',
  )
  assert.equal(await card(page, 101).getAttribute('title'), '点击查看详情')
  assert.equal(await card(page, 101).getAttribute('role'), 'link')
  const handled = await card(page, 102).innerText()
  assertHas(handled, ['未记录渠道', 'biz2', '已处理', '—', '（无报错内容）', '触发用户 -', '请求模型 -', '持续 01:00:00', '✓ 已收口', '处理方案：已切换备用渠道', '改回未处理'], 'card 102')
  assertLacks(handled, ['(#', '请求ID', '影响 1 个用户', '未处置'], 'card 102')
  const ignored = await card(page, 103).innerText()
  assertHas(ignored, ['gpt-pool', '(#15)', '不需要处理', '400', '原因：调用方参数错误', '改回未处理'], 'card 103')
  assert.equal(await card(page, 101).locator('b[title="req-aaa-111"]').count(), 1, 'request id title attr')
  await shot(page, 'errmon-list-pc')
})

await check('AC-4 未处理事件的持续时长每秒走动，已处置的定格', async () => {
  const read = async (id) => (await card(page, id).innerText()).match(/持续\s*(\d{2}:\d{2}:\d{2})/)?.[1]
  const before = await read(101)
  await page.waitForTimeout(1200)
  const after = await read(101)
  assert.ok(before && after && before !== after, `101 duration ${before} → ${after}`)
  assert.equal(await read(102), '01:00:00')
  return `${before} → ${after}`
})

await check('AC-4 状态胶囊、状态码回车、请求 ID 反查不带状态', async () => {
  let request = await expectRequest(state, isEvents, () => statusTab(page, '全部').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20' })
  request = await expectRequest(state, isEvents, () => statusTab(page, '已处理').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20', status: 'handled' })
  request = await expectRequest(state, isEvents, () => statusTab(page, '不需要处理').click())
  assert.equal(request.params.status, 'ignored')
  request = await expectRequest(state, isEvents, () => statusTab(page, '未处理').click())
  assert.equal(request.params.status, 'unhandled')

  await codeInput(page).fill('999')
  request = await expectRequest(state, isEvents, () => codeInput(page).press('Enter'))
  assert.deepEqual(request.params, { p: '1', page_size: '20', status_code: '999', status: 'unhandled' })
  await page.waitForSelector('text=暂无报错事件。业务站每分钟采集一次，新发生的报错将自动出现在这里。')
  await codeInput(page).fill('')

  await requestInput(page).fill('  req-aaa-111 ')
  request = await expectRequest(state, isEvents, () => requestInput(page).press('Enter'))
  assert.deepEqual(request.params, { p: '1', page_size: '20', request_id: 'req-aaa-111' })
  await page.waitForFunction(() => document.querySelectorAll('article[data-event]').length === 1)
  assert.ok(await page.getByText('按请求 ID 反查，不限状态').isVisible())
  request = await expectRequest(state, isEvents, () => page.locator('button[aria-label="清空请求 ID / 上游请求 ID，定位所属事件"]').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20', status: 'unhandled' })
})

await check('AC-4 最近触发：改动即查询、结束端补 59 秒、起止颠倒不发请求、重置回默认', async () => {
  const from = await page.evaluate((value) => Math.floor(new Date(value).getTime() / 1000), '2026-11-29T10:00')
  const to = await page.evaluate((value) => Math.floor(new Date(value).getTime() / 1000), '2026-11-29T11:30')
  let request = await expectRequest(state, isEvents, () => startInput(page).fill('2026-11-29T10:00'))
  assert.equal(request.params.last_from, String(from))
  request = await expectRequest(state, isEvents, () => endInput(page).fill('2026-11-29T11:30'))
  assert.equal(request.params.last_from, String(from))
  assert.equal(request.params.last_to, String(to + 59))

  const before = count(state, isEvents)
  await startInput(page).fill('2026-11-29T12:00')
  await page.waitForSelector('text=开始时间晚于结束时间，请调整筛选区间。')
  await page.waitForTimeout(500)
  assert.equal(count(state, isEvents), before, 'invalid range must not query')

  await codeInput(page).fill('502')
  request = await expectRequest(state, isEvents, () => page.locator('main button:has-text("重置")').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20', status: 'unhandled' })
  for (const input of [codeInput(page), startInput(page), endInput(page), requestInput(page)]) assert.equal(await input.inputValue(), '')
  assert.equal(await statusTab(page, '未处理').getAttribute('aria-selected'), 'true')
  await page.waitForSelector('article[data-event="101"]')
})

await check('AC-4 输入框「×」清空只查询一次（旧页 §10-12 查询两次）', async () => {
  await startInput(page).fill('2026-11-29T10:00')
  await until(() => last(state, isEvents)?.params.last_from, 'start not applied')
  let before = count(state, isEvents)
  await page.locator('button[aria-label="清空输入"]').click()
  await page.waitForTimeout(600)
  assert.equal(count(state, isEvents), before + 1, 'clear should query exactly once')
  assert.equal(last(state, isEvents).params.last_from, undefined)

  await codeInput(page).fill('502')
  before = count(state, isEvents)
  await page.locator('button[aria-label="清空如 502"]').click()
  await page.waitForTimeout(600)
  assert.equal(count(state, isEvents), before + 1)
  assert.equal(await codeInput(page).inputValue(), '')
  assert.equal(await page.locator('main select').locator('xpath=..').locator('button').count(), 0, 'select has no clear button')
})

await check('AC-4 翻页使用 p 参数，末页禁用「下一页」', async () => {
  const next = page.locator('main button:has-text("下一页")')
  const prev = page.locator('main button:has-text("上一页")')
  assert.equal(await prev.isDisabled(), true)
  let request = await expectRequest(state, isEvents, () => next.click())
  assert.deepEqual(request.params, { p: '2', page_size: '20', status: 'unhandled' })
  await page.waitForSelector('article[data-event="121"]')
  assertHas(await page.locator('main').innerText(), ['共 45 条 · 第 2 / 3 页'])
  request = await expectRequest(state, isEvents, () => next.click())
  assert.equal(request.params.p, '3')
  await page.waitForSelector('article[data-event="141"]')
  assert.equal(await next.isDisabled(), true, 'next must be disabled on last page')
  request = await expectRequest(state, isEvents, () => prev.click())
  assert.equal(request.params.p, '2')
  await expectRequest(state, isEvents, () => prev.click())
  await page.waitForSelector('article[data-event="101"]')
})

await check('AC-13 业务站下拉只改变 station 参数（选项为 name || id）', async () => {
  const select = page.locator('label:has-text("业务站") select')
  const labels = (await select.locator('option').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(labels, ['全部', '业务站 A', 'biz2'])
  const before = last(state, isEvents).params
  const request = await expectRequest(state, isEvents, () => select.selectOption('biz1'))
  const { station, ...rest } = request.params
  assert.equal(station, 'biz1')
  assert.deepEqual(rest, before)
  const overview = await until(() => state.requests.filter(isOverview).find((item) => item.params.station === 'biz1'), 'overview not refreshed for station')
  assert.deepEqual(overview.params, { station: 'biz1' })
  await page.waitForFunction(() => document.querySelector('.kpi .num')?.textContent === '3')
  await expectRequest(state, isEvents, () => select.selectOption(''))
  return JSON.stringify(request.params)
})

await check('AC-6 改回未处理确认框：有正文、遮罩与 ESC 无效、危险样式、取消不发请求', async () => {
  await card(page, 102).locator('button:has-text("改回未处理")').click()
  const confirm = page.locator('[role="alertdialog"]')
  await confirm.waitFor()
  assertHas(await confirm.innerText(), ['改回未处理', '改回后该事件将重新接收满足合并键的新报错日志。改回前已进入其他事件的日志不会迁回。'])
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await confirm.isVisible(), true, 'confirm closed by overlay/ESC')
  const okBg = await confirm.locator('button:has-text("确认")').evaluate((el) => getComputedStyle(el).backgroundColor)
  assert.equal(okBg, 'oklch(0.586 0.253 17.585)')
  await shot(page, 'errmon-confirm-pc')
  const reopens = count(state, (item) => item.method === 'POST')
  await confirm.locator('button:has-text("取消")').click()
  await page.waitForTimeout(300)
  assert.equal(count(state, (item) => item.method === 'POST'), reopens, 'cancel must not send')
  assert.equal(await page.locator('[role="alertdialog"]').count(), 0)
})

await check('AC-4 改回未处理：POST reopen 无请求体，成功提示并按当前页刷新', async () => {
  const isReopen = byPath('/f/errmon/api/events/102/reopen', 'POST')
  const reloads = count(state, isEvents)
  await card(page, 102).locator('button:has-text("改回未处理")').click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  await until(() => count(state, isReopen) === 1, 'reopen not sent')
  assert.equal(last(state, isReopen).body, null)
  assert.ok((await waitToast(page, '已改回未处理')).includes('已改回未处理'))
  await until(() => count(state, isEvents) > reloads, 'list not reloaded')
  assert.equal(last(state, isEvents).params.p, '1')
})

await check('AC-7 处置弹窗：遮罩与 ESC 不关闭、内容保留、右上角关闭；再次打开复位', async () => {
  await card(page, 101).locator('button:has-text("处理")').click()
  const dialog = page.locator('[role="dialog"][aria-label="处置事件 #101"]')
  await dialog.waitFor()
  assertHas(await dialog.innerText(), ['处置事件 #101', '已处理', '不需要处理', '处置后该事件不再接收新报错日志；同类问题再次发生会新建独立事件，不带入本次结论。', '取消', '确认'])
  assert.equal(await dialog.locator('textarea').getAttribute('placeholder'), '填写处理方案，或不需要处理的原因（必填）')
  assert.equal(await dialog.locator('label:has-text("已处理") input').isChecked(), true)
  await dialog.locator('label:has-text("不需要处理") input').check()
  await dialog.locator('textarea').fill('已联系上游')
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await dialog.isVisible(), true, 'form dialog closed by overlay/ESC')
  assert.equal(await dialog.locator('textarea').inputValue(), '已联系上游')
  await shot(page, 'errmon-handle-pc')
  await dialog.locator('button[aria-label="关闭"]').click()
  assert.equal(await page.locator('[role="dialog"]').count(), 0)
  await card(page, 101).locator('button:has-text("处理")').click()
  await dialog.waitFor()
  assert.equal(await dialog.locator('textarea').inputValue(), '')
  assert.equal(await dialog.locator('label:has-text("已处理") input').isChecked(), true)
  await dialog.locator('button:has-text("取消")').click()
})

await check('AC-4 处置：空说明不发请求；请求体 {status, resolution} 去首尾空白、不带 operator', async () => {
  const isHandle = byPath('/f/errmon/api/events/101/handle', 'POST')
  await card(page, 101).locator('button:has-text("处理")').click()
  const dialog = page.locator('[role="dialog"]')
  await dialog.locator('textarea').fill('   ')
  await dialog.locator('button:has-text("确认")').click()
  assert.ok((await waitToast(page, '请填写处理方案或原因')).includes('请填写处理方案或原因'))
  assert.equal(count(state, isHandle), 0)
  await dialog.locator('label:has-text("不需要处理") input').check()
  await dialog.locator('textarea').fill('  调用方参数错误  ')
  const reloads = count(state, isEvents)
  await dialog.locator('button:has-text("确认")').click()
  await until(() => count(state, isHandle) === 1, 'handle not sent')
  assert.deepEqual(JSON.parse(last(state, isHandle).body), { status: 'ignored', resolution: '调用方参数错误' })
  assert.ok((await waitToast(page, '已处置')).includes('已处置'))
  await page.waitForSelector('[role="dialog"]', { state: 'detached' })
  await until(() => count(state, isEvents) > reloads, 'list not reloaded')
  return last(state, isHandle).body
})

await check('AC-16 处置提交中重复点击只发一次', async () => {
  const isHandle = byPath('/f/errmon/api/events/101/handle', 'POST')
  const before = count(state, isHandle)
  state.writeDelay = 1500
  await card(page, 101).locator('button:has-text("处理")').click()
  const dialog = page.locator('[role="dialog"]')
  await dialog.locator('textarea').fill('扩容后恢复')
  const ok = dialog.locator('footer button').last()
  await ok.click()
  await ok.click({ force: true, timeout: 1000 }).catch(() => undefined)
  assert.equal(await ok.isDisabled(), true, 'submit button should be disabled while pending')
  assert.equal((await ok.innerText()).trim(), '提交中…')
  await page.waitForTimeout(1800)
  state.writeDelay = 0
  assert.equal(count(state, isHandle), before + 1, `POST count ${count(state, isHandle) - before}`)
  await page.waitForSelector('[role="dialog"]', { state: 'detached' })
})

await check('AC-16 改回未处理提交中重复点击只发一次', async () => {
  const isReopen = byPath('/f/errmon/api/events/103/reopen', 'POST')
  state.writeDelay = 1500
  const button = card(page, 103).locator('button:has-text("改回未处理")')
  await button.click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  await until(() => count(state, isReopen) === 1, 'reopen not sent')
  assert.equal(await button.isDisabled(), true, 'reopen button should be disabled while pending')
  await button.click({ force: true, timeout: 1000 }).catch(() => undefined)
  await page.waitForTimeout(300)
  assert.equal(await page.locator('[role="alertdialog"]').count(), 0, 'second confirm opened')
  await page.waitForTimeout(1500)
  state.writeDelay = 0
  assert.equal(count(state, isReopen), 1)
})

await check('AC-14 列表请求失败：保留数据、显示原因并可重试', async () => {
  state.failEvents = 1
  await page.locator('main button:has-text("查询")').click()
  await page.waitForSelector('[role="alert"]:has-text("加载失败：上游超时")')
  assert.equal(await card(page, 101).count(), 1, 'cards cleared on error')
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.waitForSelector('[role="alert"]', { state: 'detached' })
  assert.equal(await card(page, 101).count(), 1)
})

await check('AC-14 翻页失败后页码与显示一致，再点「下一页」不跳页（旧页 §10-2）', async () => {
  state.failEvents = 1
  await expectRequest(state, isEvents, () => page.locator('main button:has-text("下一页")').click())
  await page.waitForSelector('[role="alert"]:has-text("上游超时")')
  assertHas(await page.locator('main').innerText(), ['共 45 条 · 第 1 / 3 页'])
  const request = await expectRequest(state, isEvents, () => page.locator('main button:has-text("下一页")').click())
  assert.equal(request.params.p, '2')
  await page.waitForSelector('article[data-event="121"]')
  await page.waitForSelector('[role="alert"]', { state: 'detached' })
  await expectRequest(state, isEvents, () => page.locator('main button:has-text("上一页")').click())
  await page.waitForSelector('article[data-event="101"]')
})

await check('AC-14 写请求 403：提示可读原因，弹窗与已填内容保留', async () => {
  state.forbid = true
  await card(page, 101).locator('button:has-text("处理")').click()
  const dialog = page.locator('[role="dialog"]')
  await dialog.locator('textarea').fill('临时处理')
  await dialog.locator('button:has-text("确认")').click()
  assert.ok((await waitToast(page, '处置失败')).includes('处置失败：当前账号没有执行该操作的权限（403）'))
  assert.equal(await dialog.isVisible(), true)
  assert.equal(await dialog.locator('textarea').inputValue(), '临时处理')
  await dialog.locator('button:has-text("取消")').click()
  await card(page, 102).locator('button:has-text("改回未处理")').click()
  await page.locator('[role="alertdialog"] button:has-text("确认")').click()
  assert.ok((await waitToast(page, '操作失败')).includes('操作失败：当前账号没有执行该操作的权限（403）'))
  assert.equal(await card(page, 102).count(), 1)
  state.forbid = false
})

await check('深链往返：从详情返回列表时筛选与页码保留（浏览器后退同样保留）', async () => {
  await expectRequest(state, isEvents, () => statusTab(page, '全部').click())
  await codeInput(page).fill('502')
  const before = await expectRequest(state, isEvents, () => codeInput(page).press('Enter'))
  // 点卡片正文（非按钮区）进入详情。
  await card(page, 101).getByText(fx.event(101).first_content).click()
  await page.waitForSelector('text=影响范围统计')
  assert.equal(await routePath(page), '/f/errmon/detail?event=101')
  assertHas(await page.locator('nav[aria-label="面包屑"]').innerText(), ['报错监控', '/', '事件详情'])
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '报错监控')
  const after = await expectRequest(state, isEvents, () => backToList(page))
  assert.equal(await routePath(page), '/f/errmon/')
  assert.deepEqual(after.params, before.params)
  assert.equal(await statusTab(page, '全部').getAttribute('aria-selected'), 'true')
  assert.equal(await codeInput(page).inputValue(), '502')

  await card(page, 103).focus()
  await page.keyboard.press('Enter')
  await page.waitForSelector('h2:has-text("400 报错事件")')
  const back = await expectRequest(state, isEvents, () => page.goBack())
  assert.deepEqual(back.params, before.params)
  assert.equal(await codeInput(page).inputValue(), '502')
  await expectRequest(state, isEvents, () => page.locator('main button:has-text("重置")').click())
  return JSON.stringify(before.params)
})

// ---------- 事件详情 ----------

await check('AC-4 详情页：事件头、影响范围统计、处理记录与请求参数', async () => {
  const mark = state.requests.length
  await openDetailFromList(page, 101)
  await page.waitForSelector('text=跨站调用链路')
  const ev = fx.event(101)
  const head = await page.locator('main section').first().innerText()
  assertHas(head, [
    '502 报错事件',
    '（claude-pool #12）',
    '未处理',
    '未处置',
    '事件ID 101',
    '业务站 biz1',
    '请求模型 claude-opus-4-8',
    `首次报错 ${fmtTime(ev.first_seen)}`,
    '持续时长',
    '首个请求ID req-aaa-111',
    `合并键 ${ev.merge_key}`,
  ])
  assert.equal(await page.locator('main section').first().locator('button:has-text("处理")').count(), 1)
  assert.equal(await page.locator('main button:has-text("改回未处理")').count(), 0)
  const stats = await page.locator('section:has(h3:has-text("影响范围统计"))').innerText()
  assertHas(stats, [`${fmtShort(ev.last_seen)} 最近发生时间`, '37 累计报错条数', '9 影响调用次数', '3 影响用户数', '4 影响令牌数', '2 影响 IP 数'])
  const timeline = await page.locator('section:has(h3:has-text("处理记录"))').innerText()
  assertHas(timeline, [
    '事件创建',
    fmtTime(ev.first_seen),
    `首条业务站报错日志触发，合并键 ${ev.merge_key}`,
    '最近一次报错',
    fmtTime(ev.last_seen),
    '累计 37 条报错日志 · 9 次调用 · 3 个用户',
  ])
  assertLacks(timeline, ['标记为'])
  const fresh = state.requests.slice(mark)
  const find = (path) => fresh.find(byPath(path))
  assert.ok(find('/f/errmon/api/events/101'), 'event not requested')
  assert.deepEqual(find('/f/errmon/api/events/101/logs')?.params, { page_size: '100' })
  assert.deepEqual(find('/f/errmon/api/events/101/users')?.params, {})
  assert.deepEqual(find('/f/errmon/api/events/101/calls')?.params, { p: '1', page_size: '20' })
  assert.deepEqual(find('/f/errmon/api/events/101/channels')?.params, {})
  assert.equal(await detailTab(page, '① 本次调用链').getAttribute('aria-selected'), 'true')
  assert.equal(await page.locator('main iframe').count(), 0)
  await shot(page, 'errmon-detail-pc', { fullPage: true })
})

await check('AC-4 Tab① 本次调用链：节点条、跨站链路、部分主站不可达', async () => {
  const trace = last(state, isTrace)
  assert.deepEqual(trace.params, { station: 'biz1', request_id: 'req-aaa-111', upstream_request_id: 'up-bbb-222', id: '9001' })
  const panel = await tabPanel(page, '本次调用链').innerText()
  assertHas(panel, [
    '创建本事件的首次业务站调用及其跨站链路。上方为命中的站点节点，点击节点筛选下方日志；主站数据由 日志归集 实时查询，不落本地表，查不到即显示占位而非报错。',
    '业务站 · biz1',
    'claude-pool',
    `502 · ${fmtShort(fx.event(101).first_seen)}`,
    '中国主站',
    'up-ch-2',
    '2 次尝试 · 含报错',
    '跨站调用链路 · request_id req-aaa-111',
    '报错',
    '正常',
    '渠道 up-ch-1 (#201)',
    '耗时 3s',
    'rid req-aaa-111 → up up-bbb-222',
    '部分主站不可达：海外主站（timeout）',
  ])
  assert.equal(await tabPanel(page, '本次调用链').locator('pre').first().innerText(), 'upstream error: do request failed')
})

await check('AC-4 Tab② 影响范围：统计、用户表、调用表筛选与分页（p 参数）', async () => {
  await detailTab(page, '② 影响范围').click()
  const panel = tabPanel(page, '影响范围')
  assertHas(await panel.innerText(), [
    '本事件影响到的全部用户与全部报错调用。合并键不含用户维度，故同一处故障的所有受影响用户都归在这里；点击任意一行看该次调用的完整日志详情。',
    '3 受影响用户数',
    '9 报错调用数',
    '4 涉及令牌数',
    '2 涉及 IP 数',
    '受影响用户',
    '全部报错调用（点击查看详情）',
  ])
  const tables = panel.locator('table')
  const userHead = (await tables.nth(0).locator('thead th').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(userHead, ['用户', '令牌', '调用次数', '报错条数', '首次', '最近'])
  const users = await tables.nth(0).locator('tbody tr').allInnerTexts()
  assert.equal(users.length, 3)
  assertHas(users[0], ['alice', 'prod-key', 'backup-key', '5', '20'])
  assertHas(users[2], ['-', 'anon-key', '1', '7'])
  const callHead = (await tables.nth(1).locator('thead th').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(callHead, ['时间', '用户', '令牌', 'request_id', 'IP', '渠道 / 模型', '状态码', '尝试', '报错内容', ''])
  const calls = await tables.nth(1).locator('tbody tr').allInnerTexts()
  assert.equal(calls.length, 20)
  assertHas(calls[0], [fmtShort(fx.event(101).first_seen), 'alice', 'prod-key', 'req-aaa-111', '10.0.0.8', 'claude-pool / claude-opus-4-8', '502', '3 次', 'upstream error: do request failed', '查看详情'])
  assertHas(calls[2], ['（缺失）', '—'])
  assertHas(await panel.innerText(), ['共 25 次调用 · 第 1 / 2 页'])
  await shot(page, 'errmon-impact-pc', { fullPage: true })

  const isCalls = byPath('/f/errmon/api/events/101/calls')
  let request = await expectRequest(state, isCalls, () => panel.locator('button:has-text("下一页")').click())
  assert.deepEqual(request.params, { p: '2', page_size: '20' })
  await page.waitForFunction(() => document.querySelectorAll('[role="tabpanel"][aria-label="影响范围"] table')[1]?.querySelectorAll('tbody tr').length === 5)
  assertHas(await panel.innerText(), ['第 2 / 2 页'])
  assert.equal(await panel.locator('button:has-text("下一页")').isDisabled(), true)

  const filter = panel.locator('input[placeholder="按 request_id / 上游请求 ID 筛选，支持片段"]')
  await filter.fill('zzz')
  request = await expectRequest(state, isCalls, () => panel.locator('button:has-text("筛选")').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20', request_id: 'zzz' })
  await panel.getByText('没有匹配「zzz」的调用，试试更短的片段').waitFor()
  assert.equal(await panel.locator('button:has-text("下一页")').count(), 0, 'pager should hide for single page')
  await filter.fill('aaa')
  request = await expectRequest(state, isCalls, () => filter.press('Enter'))
  assert.equal(request.params.request_id, 'aaa')
  await page.waitForFunction(() => document.querySelectorAll('[role="tabpanel"][aria-label="影响范围"] table')[1]?.querySelectorAll('tbody tr').length === 1)
  request = await expectRequest(state, isCalls, () => panel.locator('button:has-text("清空")').click())
  assert.deepEqual(request.params, { p: '1', page_size: '20' })
  assert.equal(await filter.inputValue(), '')
  await page.waitForFunction(() => document.querySelectorAll('[role="tabpanel"][aria-label="影响范围"] table')[1]?.querySelectorAll('tbody tr').length === 20)
})

await check('AC-4 Tab③ 渠道情况', async () => {
  await detailTab(page, '③ 渠道情况').click()
  const panel = tabPanel(page, '渠道情况')
  assertHas(await panel.innerText(), [
    '本事件涉及的业务站路由渠道及其报错事实。',
    '一期仅展示业务站侧路由渠道：上游实际承接渠道需跨站追溯获得（见「本次调用链」），未落本地表；渠道在各分组中的优先级 / 权重需要「渠道配置快照」表，一期未采集，故不展示。本页只回显报错事实，不推断未报错渠道是否正常。',
  ])
  const head = (await panel.locator('thead th').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(head, ['渠道', '模型', '状态码', '报错条数', '影响调用', '影响用户', '首次', '最近'])
  const rows = await panel.locator('tbody tr').allInnerTexts()
  assert.equal(rows.length, 1)
  assertHas(rows[0], ['claude-pool #12', 'claude-opus-4-8', '502', '37', '9', '3', fmtShort(fx.event(101).first_seen), fmtShort(fx.event(101).last_seen)])
})

await check('AC-4 日志抽屉：字段、人民币换算、Token、链路与原文（命中已加载日志不再请求）', async () => {
  await detailTab(page, '② 影响范围').click()
  const currencyBefore = count(state, byPath('/f/errmon/api/currency'))
  await tabPanel(page, '影响范围').locator('table').nth(1).locator('tbody tr', { hasText: 'req-aaa-111' }).click()
  const drawer = page.locator('[role="dialog"][aria-label="日志详情"]')
  await drawer.waitFor()
  await drawer.getByText('本站 发起').waitFor()
  const body = await drawer.innerText()
  const log = fx.log(101, 9001)
  assertHas(body, [
    '基础信息',
    '日志 ID 9001',
    `时间 ${fmtTime(log.created_at)}`,
    '类型 错误',
    '用户 alice',
    '令牌 prod-key (#31)',
    '模型 claude-opus-4-8',
    '渠道 claude-pool (#12)',
    '分组 vip',
    'IP 10.0.0.8',
    '计费与性能',
    '额度 12,345 ¥0.1728',
    '7.0s 总',
    '1.5s 首字',
    '流式 流式',
    'Token 用量',
    '输入 / 输出 入 100 → 出 20 共 120',
    '缓存读取（命中） 120',
    '请求标识',
    'request_id req-aaa-111',
    'upstream_request_id up-bbb-222',
    '请求链路',
    '部分主站查询失败（不影响已命中节点）',
    '· 海外主站：timeout',
    '本站 发起',
    '当前',
    '主站 中国主站',
    'HTTP 429 · code=rate_limit · upstream_error',
    'rate limited by provider',
    '降级路径：201 → 202',
    '倍率与价格',
    '模型倍率 2.5',
    '补全倍率 5',
    '分组倍率 1',
    '管理员信息',
    '实际渠道链',
    '其他信息',
    'status_code 502',
    'error_code bad_gateway',
    '原始 content',
    '原始 other',
  ])
  assert.equal(count(state, byPath('/f/errmon/api/events/101/logs/9001')), 0, 'cached log should not be refetched')
  assert.equal(count(state, byPath('/f/errmon/api/currency')), currencyBefore + 1)
  assert.deepEqual(last(state, byPath('/f/errmon/api/currency')).params, { station: 'biz1' })
  assert.deepEqual(last(state, isTrace).params, { station: 'biz1', request_id: 'req-aaa-111', upstream_request_id: 'up-bbb-222', id: '9001' })
  assert.equal(await drawer.locator('details[open]').count(), 0, 'raw blocks should start collapsed')
  await shot(page, 'errmon-drawer-pc')
  const copy = drawer.locator('button:has-text("复制")').first()
  await copy.click()
  await drawer.locator('button:has-text("已复制")').waitFor()
  await drawer.locator('summary:has-text("原始 content")').click()
  assert.ok((await drawer.locator('details[open] pre').innerText()).includes('"message": "upstream error: do request failed"'), 'raw content not pretty printed')
  await drawer.locator('div.overflow-auto').first().evaluate((el) => {
    el.scrollTop = el.scrollHeight
  })
  await shot(page, 'errmon-drawer-pc-bottom')
  await page.keyboard.press('Escape')
  await page.waitForSelector('[role="dialog"][aria-label="日志详情"]', { state: 'detached' })
})

await check('AC-4 抽屉按需拉取单条日志、同站不重复取汇率、缺日志 ID 时提示', async () => {
  const table = tabPanel(page, '影响范围').locator('table').nth(1)
  const currencyBefore = count(state, byPath('/f/errmon/api/currency'))
  await table.locator('tbody tr', { hasText: 'req-ccc-333' }).click()
  const drawer = page.locator('[role="dialog"][aria-label="日志详情"]')
  await drawer.waitFor()
  await drawer.getByText('上游日志未获取：主站未标记').waitFor()
  assert.equal(count(state, byPath('/f/errmon/api/events/101/logs/9050')), 1)
  assert.equal(count(state, byPath('/f/errmon/api/currency')), currencyBefore, 'currency refetched for same station')
  const body = await drawer.innerText()
  assertHas(body, ['日志 ID 9050', '类型 -', '额度 -', '耗时 -', '流式 非流', '入 0 → 出 0 共 0', 'request_id req-ccc-333', 'upstream_request_id -', '↳ 上游日志未获取：主站未标记'])
  assertLacks(body, ['倍率与价格', '管理员信息', '其他信息'])
  assert.deepEqual(last(state, isTrace).params, { station: 'biz1', request_id: 'req-ccc-333', id: '9050' })
  await page.mouse.click(5, 300)
  await page.waitForSelector('[role="dialog"][aria-label="日志详情"]', { state: 'detached' })
  await table.locator('tbody tr', { hasText: '（缺失）' }).click()
  assert.ok((await waitToast(page, '缺少上游日志 ID')).includes('该调用缺少上游日志 ID，无法查看详情'))
  assert.equal(await page.locator('[role="dialog"][aria-label="日志详情"]').count(), 0)
})

await check('抽屉链路结果不串写（旧页 §三-10-5）', async () => {
  const table = tabPanel(page, '影响范围').locator('table').nth(1)
  state.traceDelay['9001'] = 1500
  await table.locator('tbody tr', { hasText: 'req-aaa-111' }).click()
  const drawer = page.locator('[role="dialog"][aria-label="日志详情"]')
  await drawer.getByText('链路加载中…').waitFor()
  await page.keyboard.press('Escape')
  await page.waitForSelector('[role="dialog"][aria-label="日志详情"]', { state: 'detached' })
  await table.locator('tbody tr', { hasText: 'req-ccc-333' }).click()
  await drawer.getByText('上游日志未获取：主站未标记').waitFor()
  await page.waitForTimeout(1800)
  delete state.traceDelay['9001']
  const body = await drawer.innerText()
  assertHas(body, ['日志 ID 9050', '上游日志未获取：主站未标记'])
  assertLacks(body, ['up-ch-1', '降级路径'])
  await page.keyboard.press('Escape')
})

await check('AC-4 详情页处置：请求体与成功后整页重新拉取', async () => {
  const isHandle = byPath('/f/errmon/api/events/101/handle', 'POST')
  const reloaded = ['', '/logs', '/users', '/calls', '/channels'].map((suffix) => byPath(`/f/errmon/api/events/101${suffix}`))
  const handles = count(state, isHandle)
  const fetches = reloaded.map((filter) => count(state, filter))
  await page.locator('main section').first().locator('button:has-text("处理")').click()
  const dialog = page.locator('[role="dialog"][aria-label="处置事件 #101"]')
  await dialog.locator('textarea').fill('扩容后恢复')
  await dialog.locator('button:has-text("确认")').click()
  await until(() => count(state, isHandle) === handles + 1, 'handle not sent')
  assert.deepEqual(JSON.parse(last(state, isHandle).body), { status: 'handled', resolution: '扩容后恢复' })
  assert.ok((await waitToast(page, '已处置')).includes('已处置'))
  // 事件头、统计、处理记录与三个 Tab 全部重新拉取；Tab② 回到第 1 页。
  await until(() => reloaded.every((filter, index) => count(state, filter) > fetches[index]), 'event and tabs not refetched')
  assert.deepEqual(last(state, reloaded[3]).params, { p: '1', page_size: '20' })
})

await check('AC-4 已处理事件详情：处置说明、处理记录、改回未处理（确认框有正文）', async () => {
  await page.goto('about:blank')
  await page.goto(detailURL(102))
  await page.waitForSelector('h2:has-text("报错事件")')
  const ev = fx.event(102)
  const head = await page.locator('main section').first().innerText()
  assertHas(head, ['— 报错事件', '（未记录渠道）', '已处理', '✓ 已收口', '处理方案：已切换备用渠道', `（- · ${fmtTime(ev.handled_at)}）`, '请求模型 -', '首个请求ID -'])
  const headButtons = (await page.locator('main section').first().locator('button').allInnerTexts()).map((value) => value.trim())
  assert.deepEqual(headButtons, ['改回未处理'])
  await page.getByText('暂无日志').waitFor()
  const timeline = await page.locator('section:has(h3:has-text("处理记录"))').innerText()
  assertHas(timeline, ['标记为已处理', fmtTime(ev.handled_at), '已切换备用渠道　（操作人 -）'])

  const isReopen = byPath('/f/errmon/api/events/102/reopen', 'POST')
  const isEvent = byPath('/f/errmon/api/events/102')
  const before = count(state, isReopen)
  const fetches = count(state, isEvent)
  await page.locator('main button:has-text("改回未处理")').click()
  const confirm = page.locator('[role="alertdialog"]')
  assertHas(await confirm.innerText(), ['改回后该事件将重新接收满足合并键的新报错日志。改回前已进入其他事件的日志不会迁回。'])
  await confirm.locator('button:has-text("确认")').click()
  await until(() => count(state, isReopen) === before + 1, 'reopen not sent')
  assert.equal(last(state, isReopen).body, null)
  assert.ok((await waitToast(page, '已改回未处理')).includes('已改回未处理'))
  await until(() => count(state, isEvent) > fetches, 'event not refetched')
})

await check('深链：/app/#<编码后的 /f/errmon/detail?event=<id>> 直接打开该事件', async () => {
  await page.goto('about:blank')
  await page.goto(detailURL(103))
  await page.waitForSelector('h2:has-text("400 报错事件")')
  assertHas(await page.locator('nav[aria-label="面包屑"]').innerText(), ['报错监控', '事件详情'])
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '报错监控')
  assert.equal(await page.locator('main iframe').count(), 0)
  // Go 侧 shell.RedirectToApp 产出的格式（url.PathEscape，= 不编码）。
  await page.goto('about:blank')
  await page.goto(`${baseURL}/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent=101`)
  await page.waitForSelector('h2:has-text("502 报错事件")')

  const events = (item) => item.path.startsWith('/f/errmon/api/events/')
  await page.goto('about:blank')
  const before = count(state, events)
  await page.goto(`${baseURL}/app/#%2Ff%2Ferrmon%2Fdetail`)
  await page.waitForSelector('h2:has-text("缺少 event 参数")')
  await page.waitForTimeout(300)
  assert.equal(count(state, events), before, 'missing event must not request')
  await page.goto('about:blank')
  await page.goto(detailURL(999))
  await page.waitForSelector('h2:has-text("加载失败：事件不存在")')
  assert.ok(await page.locator('main button:has-text("重试")').isVisible())
})

await check('控制台无脚本错误（PC）', async () => {
  assert.deepEqual(pc.errors.filter((item) => !item.includes('Failed to load resource')), [])
})
await pc.context.close()

// ---------- 只读账号 ----------

await check('AC-8 只读账号：处理 / 改回未处理禁用并提示，查看详情可用', async () => {
  const ro = await openList(viewports.pc, { readonly: true })
  const p = ro.page
  assert.ok((await p.locator('main').innerText()).includes('当前账号对本页只有查看权限，写操作已禁用'))
  const writes = p.locator('main article button', { hasText: /^(处理|改回未处理)$/ })
  const total = await writes.count()
  assert.equal(total, 3)
  for (let i = 0; i < total; i += 1) {
    assert.equal(await writes.nth(i).isDisabled(), true, `list button ${i} enabled`)
    assert.equal(await writes.nth(i).getAttribute('title'), '只读权限，无法操作')
  }
  assert.equal(await card(p, 101).locator('button:has-text("查看详情")').isDisabled(), false)
  await shot(p, 'errmon-readonly-pc')
  await openDetailFromList(p, 101)
  const handle = p.locator('main section').first().locator('button:has-text("处理")')
  assert.equal(await handle.isDisabled(), true)
  assert.equal(await handle.getAttribute('title'), '只读权限，无法操作')
  await p.goto('about:blank')
  await p.goto(detailURL(102))
  const reopen = p.locator('main button:has-text("改回未处理")')
  await reopen.waitFor()
  assert.equal(await reopen.isDisabled(), true)
  assert.equal(count(ro.state, (item) => item.method === 'POST'), 0)
  assert.deepEqual(ro.errors.filter((item) => !item.includes('Failed to load resource')), [])
  await ro.context.close()
  return `${total} list write controls disabled`
})

// ---------- 移动端 ----------

await check('AC-10 390px：二级分段、筛选折叠、卡片与详情、抽屉均无横向溢出', async () => {
  const mobile = await openList(viewports.mobile)
  const p = mobile.page
  const subnav = p.getByRole('tablist', { name: '切换页面' })
  assert.ok(await subnav.isVisible(), 'MobileSubnav hidden')
  assert.deepEqual((await subnav.getByRole('tab').allInnerTexts()).map((value) => value.trim()), ['报错监控', '延迟预警'])
  assert.equal(await subnav.getByRole('tab', { name: '报错监控' }).getAttribute('aria-selected'), 'true')
  assert.equal(await codeInput(p).count(), 0, 'filters should start collapsed')
  await p.locator('main button:has-text("筛选条件")').click()
  await codeInput(p).waitFor()
  const overflows = { list: await overflowOf(p) }
  await shot(p, 'errmon-list-mobile', { fullPage: true })

  await openDetailFromList(p, 101)
  await p.waitForSelector('text=跨站调用链路')
  overflows.detail = await overflowOf(p)
  await shot(p, 'errmon-detail-mobile', { fullPage: true })
  await detailTab(p, '② 影响范围').click()
  await tabPanel(p, '影响范围').locator('button:has-text("查看详情")').first().click()
  const drawer = p.locator('[role="dialog"][aria-label="日志详情"]')
  await drawer.getByText('本站 发起').waitFor()
  overflows.drawer = await overflowOf(p)
  const drawerWidth = await drawer.evaluate((el) => el.getBoundingClientRect().width)
  assert.ok(drawerWidth <= 390, `drawer width ${drawerWidth}`)
  await shot(p, 'errmon-drawer-mobile')
  await p.keyboard.press('Escape')
  await backToList(p)
  for (const [name, value] of Object.entries(overflows)) assert.ok(value <= 0, `${name} horizontal overflow ${value}px`)
  assert.deepEqual(mobile.errors.filter((item) => !item.includes('Failed to load resource')), [])

  // 二级分段改为外壳内导航到延迟预警页（旧页在本页内渲染延迟预警卡片）。
  await p.getByRole('tablist', { name: '切换页面' }).getByRole('tab', { name: '延迟预警' }).click()
  await p.waitForFunction(() => decodeURIComponent(window.location.hash.slice(1)) === '/f/latmon/')
  await mobile.context.close()
  return JSON.stringify(overflows)
})

await browser.close()
process.exitCode = await writeResults('errmon')
