// 渠道健康原生页验收（T-05）：AC-3/4/10/13/14、余额卡跨页链接、控制台错误。
// 页面接口（/api/stations、/f/dashboard/api/**、渠道余额 targets、用户余额 watches）全部拦截并返回
// fixtures-dashboard.mjs 中的模拟数据；本页没有写操作。
import assert from 'node:assert/strict'
import { check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'
import * as fx from './fixtures-dashboard.mjs'

const credentials = await readAdminCredentials()
const browser = await launch()

const DASH = '/f/dashboard/api/'

function endpointOf(url) {
  if (url.pathname === '/api/stations') return 'stations'
  if (url.pathname.startsWith(DASH)) return url.pathname.slice(DASH.length)
  if (url.pathname === '/f/datasource/api/upstream/targets') return 'targets'
  if (url.pathname === '/f/userbalance/api/watches') return 'watches'
  return ''
}

function reply(route, body, status = 200) {
  // StrictMode 首次挂载会中止第一次请求，对已中止的请求应答会抛错，忽略即可。
  return route.fulfill({ status, contentType: 'application/json; charset=utf-8', body: JSON.stringify(body) }).catch(() => undefined)
}

async function mockDashboard(page) {
  const state = { requests: [], fail: {} }
  await page.route(
    (url) => endpointOf(url) !== '',
    async (route) => {
      const url = new URL(route.request().url())
      const name = endpointOf(url)
      const params = Object.fromEntries(url.searchParams)
      state.requests.push({ name, method: route.request().method(), params })
      if (state.fail[name] > 0) {
        state.fail[name] -= 1
        return reply(route, { error: '上游超时', code: 'upstream_error' }, 500)
      }
      switch (name) {
        case 'stations':
          return reply(route, fx.stations)
        case 'users':
          return reply(route, fx.users(params))
        case 'kpi':
          return reply(route, fx.kpi(params))
        case 'rank':
          return reply(route, fx.rank(params))
        case 'series':
          return reply(route, fx.series(params))
        case 'targets':
          return reply(route, fx.targets)
        case 'watches':
          return reply(route, fx.watches(params))
        default:
          return reply(route, { error: 'unexpected endpoint' }, 404)
      }
    },
  )
  return state
}

async function openPage(viewport = viewports.pc) {
  const session = await newPage(browser, viewport)
  const state = await mockDashboard(session.page)
  // 被测后端仍是旧二进制（/f/dashboard/ 返回旧页），直接回到外壳地址。
  await login(session.page, credentials, `/app/#${encodeURIComponent('/f/dashboard/')}`)
  await session.page.waitForSelector('h1:has-text("渠道健康")')
  await session.page.waitForFunction(() => document.querySelector('main')?.textContent?.includes('claude-备线'))
  return { ...session, state }
}

const mark = (state) => state.requests.length
const since = (state, from, name) => state.requests.slice(from).filter((item) => item.name === name)
const last = (state, name) => state.requests.filter((item) => item.name === name).at(-1)
const counts = (state, from) => state.requests.slice(from).reduce((acc, item) => ({ ...acc, [item.name]: (acc[item.name] ?? 0) + 1 }), {})

// 等指定接口各自至少收到一次请求，再多等一会儿，确认没有多余请求后再断言次数。
async function settle(page, state, from, names, quietMs = 400) {
  const deadline = Date.now() + 8000
  while (names.some((name) => since(state, from, name).length === 0)) {
    assert.ok(Date.now() < deadline, `waiting for ${names.join(',')}; got ${JSON.stringify(counts(state, from))}`)
    await page.waitForTimeout(50)
  }
  await page.waitForTimeout(quietMs)
  await page.waitForFunction(() => !document.querySelector('main')?.textContent?.includes('加载中…'))
}

const kpiTiles = (page) =>
  page.evaluate(() => [...document.querySelectorAll('[data-testid="kpis"] .kpi')].map((el) => [...el.children].map((child) => child.textContent.trim())))
const rankHeaders = (page) => page.locator('[data-testid="rank-table"] thead th').allInnerTexts()
const rankRows = (page) => page.evaluate(() => [...document.querySelectorAll('[data-testid="rank-table"] tbody tr:not(:has([data-testid="drill"]))')].map((tr) => tr.innerText.replace(/\s+/g, ' ').trim()))
const tab = (page, list, text) => page.locator(`[role="tablist"][aria-label="${list}"] button`, { hasText: text })
const activeNav = (page) => page.locator('aside button[aria-current="page"]').innerText()
const overflow = (page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
const card = (page, title) => page.locator('section', { has: page.locator('h3', { hasText: title }) })
// 分段按钮带 150ms 颜色过渡，截图前等选中项背景变成 accent。
const settledTab = (page, list) =>
  page.waitForFunction((name) => {
    const el = document.querySelector(`[role="tablist"][aria-label="${name}"] button[aria-selected="true"]`)
    return el && getComputedStyle(el).backgroundColor === 'rgb(18, 111, 104)'
  }, list)

const pc = await openPage()
const { page, state } = pc

await check('AC-3 原生渲染，内容区没有 iframe', async () => {
  assert.equal(await page.locator('main iframe').count(), 0)
  assert.equal((await activeNav(page)).trim(), '渠道健康')
  assert.equal(decodeURIComponent(new URL(page.url()).hash.slice(1)), '/f/dashboard/')
  const header = await page.locator('main header').first().innerText()
  assert.ok(header.includes('多维数据分析 · 按渠道/用户/令牌/模型/时间分析调用量、消耗金额、错误率 · 数据源 主站 logs 表'), header)
})

await check('AC-4 默认请求参数（站点取列表首项、今日、全部用户、渠道维度）', async () => {
  const first = (name) => state.requests.find((item) => item.name === name)?.params
  assert.ok(first('stations'), 'stations not requested')
  assert.deepEqual(first('users'), { station: 'main1', range: 'today', n: '200' })
  assert.deepEqual(first('kpi'), { station: 'main1', range: 'today', user_id: '0' })
  assert.deepEqual(first('rank'), { station: 'main1', dim: 'channel', range: 'today', user_id: '0', n: '50' })
  assert.deepEqual(first('watches'), { station: 'main1' })
  assert.deepEqual(first('targets'), {}, 'targets must not carry station or view=monitor')
  assert.equal(first('series'), undefined, 'series requested before choosing 时间趋势')
  assert.equal(await page.locator('label:has-text("站点") select').inputValue(), 'main1')
  assert.equal(await page.locator('label:has-text("用户") select').inputValue(), '0')
  assert.equal(await tab(page, '时间', '今日').getAttribute('aria-selected'), 'true')
  assert.equal(await tab(page, '分析维度', '渠道维度').getAttribute('aria-selected'), 'true')
  assert.equal(await tab(page, '排行指标', '消耗金额').getAttribute('aria-selected'), 'true')
  const userOptions = await page.locator('label:has-text("用户") select option').allInnerTexts()
  assert.deepEqual(userOptions, ['全部用户', 'alice', '#12'])
  return JSON.stringify(counts(state, 0))
})

await check('AC-4 KPI 数值、环比与颜色', async () => {
  assert.deepEqual(await kpiTiles(page), [
    ['总调用次数', '12.3K', '↑ 12.3% vs 上周期'],
    ['总 Token', '9.88M', '↓ 5.5% vs 上周期'],
    ['总消耗', '$123.46', '较上周期持平'],
    ['成功率', '99.6%', '失败率 0.4%'],
    ['错误数', '55', '↑ 20.0% vs 上周期'],
  ])
  const deltaClass = (label) => page.locator('[data-testid="kpis"] .kpi', { hasText: label }).locator('span').last().getAttribute('class')
  assert.match(await deltaClass('总调用次数'), /emerald/, 'calls up should be green')
  assert.match(await deltaClass('总 Token'), /rose/, 'tokens down should be red')
  assert.match(await deltaClass('错误数'), /rose/, 'errors up should be red (inverted)')
  await shot(page, 'dashboard-pc', { fullPage: true })
})

await check('AC-4 余额告警卡：数量、前 6 条、部分不可用、文案', async () => {
  const channel = card(page, '渠道余额')
  const user = card(page, '用户余额')
  assert.equal((await channel.locator('h3 span').last().innerText()).trim(), '8', 'below count includes the disabled target (targets without view=monitor)')
  const channelItems = await channel.locator('[data-testid="alert-item"]').allInnerTexts()
  assert.equal(channelItems.length, 6)
  assert.match(channelItems[0].replace(/\s+/g, ' '), /^OneBool 余额 156\.30 \/ 阈值 200\.00$/)
  assert.match(channelItems[1].replace(/\s+/g, ' '), /^未命名渠道 余额 3\.50 \/ 阈值 10\.00$/)
  const channelText = await channel.innerText()
  assert.ok(channelText.includes('另有 2 条未显示') && channelText.includes('部分对象状态暂不可用'), channelText)
  assert.equal((await user.locator('h3 span').last().innerText()).trim(), '2', 'disabled watch must not be counted')
  const userItems = (await user.locator('[data-testid="alert-item"]').allInnerTexts()).map((item) => item.replace(/\s+/g, ' '))
  assert.deepEqual(userItems, ['alice 用户 余额 $2.00 / 阈值 站点默认', 'prod-key 令牌 余额 $1.00 / 阈值 $5.00'])
  assert.ok((await user.innerText()).includes('部分对象状态暂不可用'))
  assert.equal(await channel.locator('a', { hasText: '余额监控' }).getAttribute('href'), `#${encodeURIComponent('/f/datasource/monitor')}`)
  assert.equal(await user.locator('a', { hasText: '用户余额' }).getAttribute('href'), `#${encodeURIComponent('/f/userbalance/')}`)
})

await check('AC-4 排行表：列、按消耗金额重排、前 15、名称回退、前三配色', async () => {
  assert.deepEqual(await rankHeaders(page), ['名次', '渠道', '消耗金额', '错误', '成功率'])
  assert.equal((await page.locator('main h3').filter({ hasText: '· 排行' }).innerText()).trim(), '渠道维度 · 排行')
  const rows = await rankRows(page)
  assert.equal(rows.length, 15, `rows=${rows.length}`)
  assert.equal(rows[0], '1 claude-备线 7 $100.00 0 100.0%')
  assert.equal(rows[1], '2 openai-主线 3 $4.00 10 99.9%')
  assert.equal(rows[2], '3 12 $1.00 40 83.3%', 'empty dim_name falls back to dim_id without a duplicate badge')
  assert.ok(!rows.some((row) => row.includes('gemini')), 'quota=0 row should fall outside the top 15')
  const tones = await page.evaluate(() => [...document.querySelectorAll('[data-testid="rank-table"] tbody tr td:first-child span')].slice(0, 4).map((el) => getComputedStyle(el).backgroundColor))
  assert.deepEqual(tones, ['rgb(251, 239, 213)', 'rgb(233, 238, 246)', 'rgb(247, 231, 222)', 'oklch(0.968 0.007 247.896)'])
  return rows.slice(0, 3).join(' | ')
})

await check('AC-4 指标切换只在前端重排，不发请求', async () => {
  const from = mark(state)
  await tab(page, '排行指标', '调用次数').click()
  assert.deepEqual(await rankHeaders(page), ['名次', '渠道', '调用次数', '错误', '成功率'])
  let rows = await rankRows(page)
  assert.ok(rows[0].startsWith('1 openai-主线 3 9.0K'), rows[0])
  assert.ok(rows[3].startsWith('4 gemini-渠道-超长名称'), rows[3])
  const nameBox = await page.locator('[data-testid="rank-table"] tbody tr').nth(3).locator('td').nth(1).locator('span').first().boundingBox()
  assert.ok(nameBox && nameBox.width <= 320, `long name not truncated: ${nameBox?.width}`)
  await tab(page, '排行指标', '错误数').click()
  assert.deepEqual(await rankHeaders(page), ['名次', '渠道', '错误数'], 'errors metric hides the 错误/成功率 columns')
  rows = await rankRows(page)
  assert.equal(rows[0], '1 12 40')
  await tab(page, '排行指标', '消耗金额').click()
  await page.waitForTimeout(300)
  assert.deepEqual(counts(state, from), {})
})

await check('AC-4 下钻明细：六项指标、展开后前三配色不变、关闭', async () => {
  await page.locator('[data-testid="rank-table"] tbody tr').first().click()
  const drill = page.locator('[data-testid="drill"]')
  await drill.waitFor()
  const text = (await drill.innerText()).replace(/\s+/g, ' ')
  assert.ok(text.startsWith('claude-备线 · 指标明细'), text)
  for (const part of ['调用次数 3.0K', '消耗金额 $100.00', 'Token 2.50M', '错误数 0', '成功率 100.0%', '失败率 0.0%']) assert.ok(text.includes(part), `missing ${part}`)
  const second = await page.evaluate(() => getComputedStyle([...document.querySelectorAll('[data-testid="rank-table"] tbody tr:not(:has([data-testid="drill"])) td:first-child span')][1]).backgroundColor)
  assert.equal(second, 'rgb(233, 238, 246)', 'rank #2 colour shifted after opening the drill panel')
  await shot(page, 'dashboard-pc-drill')
  await page.click('button[aria-label="关闭指标明细"]')
  assert.equal(await drill.count(), 0)
  await page.locator('[data-testid="rank-table"] tbody tr').nth(1).click()
  await drill.waitFor()
  await tab(page, '排行指标', '调用次数').click()
  assert.equal(await drill.count(), 0, 'drill panel should close when the metric changes')
  await tab(page, '排行指标', '消耗金额').click()
})

await check('AC-4 切时间：用户列表、KPI、余额、排行各请求一次', async () => {
  const from = mark(state)
  await tab(page, '时间', '近7天').click()
  await settle(page, state, from, ['users', 'kpi', 'rank', 'targets', 'watches'])
  assert.deepEqual(counts(state, from), { users: 1, kpi: 1, rank: 1, targets: 1, watches: 1 })
  assert.deepEqual(last(state, 'users').params, { station: 'main1', range: '7d', n: '200' })
  assert.deepEqual(last(state, 'kpi').params, { station: 'main1', range: '7d', user_id: '0' })
  assert.deepEqual(last(state, 'rank').params, { station: 'main1', dim: 'channel', range: '7d', user_id: '0', n: '50' })
  assert.deepEqual((await kpiTiles(page))[0], ['总调用次数', '86.4K', '较上周期持平'])
  assert.deepEqual((await kpiTiles(page))[4], ['错误数', '0', '↓ 100.0% vs 上周期'])
  assert.deepEqual(await page.locator('label:has-text("用户") select option').allInnerTexts(), ['全部用户', 'alice', '#12', 'dave'])
})

await check('AC-4 切用户：只重新请求 KPI、余额与排行', async () => {
  const from = mark(state)
  await page.selectOption('label:has-text("用户") select', '11')
  await settle(page, state, from, ['kpi', 'rank', 'targets', 'watches'])
  assert.deepEqual(counts(state, from), { kpi: 1, rank: 1, targets: 1, watches: 1 })
  assert.deepEqual(last(state, 'kpi').params, { station: 'main1', range: '7d', user_id: '11' })
  assert.equal(last(state, 'rank').params.user_id, '11')
  assert.equal((await kpiTiles(page))[0][1], '4.3K')
})

await check('AC-4 切维度：只请求一次排行；时间趋势请求 series', async () => {
  await tab(page, '排行指标', '调用次数').click()
  let from = mark(state)
  await tab(page, '分析维度', '用户维度').click()
  await settle(page, state, from, ['rank'])
  assert.deepEqual(counts(state, from), { rank: 1 })
  assert.deepEqual(last(state, 'rank').params, { station: 'main1', dim: 'user', range: '7d', user_id: '11', n: '50' })
  assert.deepEqual(await rankHeaders(page), ['名次', '用户', '调用次数', '错误', '成功率'], 'metric should survive a dimension switch')
  await tab(page, '排行指标', '消耗金额').click()
  assert.equal((await rankRows(page))[1], '2 12 $0.20 0 100.0%')
  from = mark(state)
  await tab(page, '分析维度', '用户维度').click()
  await settle(page, state, from, ['rank'])
  assert.deepEqual(counts(state, from), { rank: 1 }, 'clicking the selected dimension should reload it')

  await tab(page, '分析维度', '模型维度').click()
  await page.waitForFunction(() => document.querySelector('[data-testid="rank-table"]')?.textContent?.includes('claude-sonnet'))
  assert.equal(await page.locator('[data-testid="rank-table"] tbody tr').first().locator('td').nth(1).innerText(), 'claude-sonnet', 'model badge should not repeat the name')

  from = mark(state)
  await tab(page, '分析维度', '时间趋势').click()
  await settle(page, state, from, ['series'])
  assert.deepEqual(counts(state, from), { series: 1 })
  assert.deepEqual(last(state, 'series').params, { station: 'main1', range: '7d', user_id: '11' })
  assert.equal(await page.locator('[role="tablist"][aria-label="排行指标"]').count(), 0, 'metric switch should hide for the trend')
  assert.ok((await page.locator('main').innerText()).includes('时间趋势 · 按天'))
  assert.equal(await page.locator('[data-testid="trend-bar"]').count(), 16)
  const trend = await page.locator('[data-testid="trend"]').innerText()
  for (const label of ['调用次数', '错误数', '11/22', '11/29']) assert.ok(trend.includes(label), `trend missing ${label}`)
  await shot(page, 'dashboard-pc-trend')
})

await check('AC-4 趋势：今日 1 个点提示数据点不足、无数据为空状态、缺的天补 0', async () => {
  const from = mark(state)
  await tab(page, '时间', '今日').click()
  await settle(page, state, from, ['series', 'kpi', 'users'])
  assert.equal(last(state, 'series').params.range, 'today')
  assert.ok((await page.locator('main').innerText()).includes('当前范围数据点不足（建议切换到近7天 / 近30天查看趋势）'))
  const empty = mark(state)
  await page.selectOption('label:has-text("站点") select', 'biz1')
  await settle(page, state, empty, ['series'])
  assert.equal(last(state, 'series').params.station, 'biz1')
  assert.ok((await page.locator('main').innerText()).includes('该范围暂无数据'), 'zero points should show the empty state')
  await page.selectOption('label:has-text("站点") select', 'main1')
  const gaps = mark(state)
  await tab(page, '时间', '近30天').click()
  await settle(page, state, gaps, ['series'])
  assert.equal(last(state, 'series').params.range, '30d')
  assert.equal(await page.locator('[data-testid="trend-bar"]').count(), 14, 'missing days should be filled with zero bars (7 per chart)')
  const titles = await page.locator('[data-testid="trend"] figure').first().locator('[data-testid="trend-bar"]').evaluateAll((els) => els.map((el) => el.getAttribute('title')))
  assert.deepEqual(titles, ['11/22 调用次数 1.0K', '11/23 调用次数 1.3K', '11/24 调用次数 0', '11/25 调用次数 0', '11/26 调用次数 0', '11/27 调用次数 2.3K', '11/28 调用次数 2.5K'])
  const captions = await page.locator('[data-testid="trend"] figcaption').allInnerTexts()
  assert.deepEqual(captions.map((text) => text.replace(/\s+/g, ' ').trim()), ['调用次数 峰值 2.5K', '错误数 峰值 20'])
  await tab(page, '时间', '近7天').click()
  await page.waitForFunction(() => document.querySelectorAll('[data-testid="trend-bar"]').length === 16)
  await tab(page, '分析维度', '渠道维度').click()
  await page.waitForFunction(() => document.querySelector('[data-testid="rank-table"]')?.textContent?.includes('claude-备线'))
})

await check('AC-4 刷新与再次点击已选时间都重新拉取全部数据', async () => {
  let from = mark(state)
  await page.click('[data-testid="dash-filter"] button:has-text("刷新")')
  await settle(page, state, from, ['users', 'kpi', 'rank', 'targets', 'watches'])
  assert.deepEqual(counts(state, from), { users: 1, kpi: 1, rank: 1, targets: 1, watches: 1 })
  from = mark(state)
  await tab(page, '时间', '近7天').click()
  await settle(page, state, from, ['users', 'kpi', 'rank', 'targets', 'watches'])
  assert.deepEqual(counts(state, from), { users: 1, kpi: 1, rank: 1, targets: 1, watches: 1 })
})

await check('AC-13 站点下拉只改变 station 参数', async () => {
  const names = ['users', 'kpi', 'rank', 'watches']
  const before = Object.fromEntries(names.map((name) => [name, last(state, name).params]))
  const from = mark(state)
  await page.selectOption('label:has-text("站点") select', 'biz1')
  await settle(page, state, from, [...names, 'targets'])
  for (const name of names) {
    const { station, ...rest } = last(state, name).params
    const { station: previous, ...expected } = before[name]
    assert.equal(previous, 'main1')
    assert.equal(station, 'biz1', `${name} station`)
    assert.deepEqual(rest, expected, `${name} changed more than station`)
  }
  assert.deepEqual(last(state, 'targets').params, {})
  assert.deepEqual((await kpiTiles(page))[3], ['成功率', '—', '失败率 —'], 'no samples: both rates show —')
  assert.equal((await kpiTiles(page))[0][1], '0')
  assert.ok((await page.locator('main').innerText()).includes('该范围暂无数据'))
  const userSelect = page.locator('label:has-text("用户") select')
  assert.equal(await userSelect.inputValue(), '11', 'user filter kept across stations')
  assert.equal(await userSelect.locator('option:checked').innerText(), 'alice（不在当前列表）')
  assert.ok((await card(page, '用户余额').innerText()).includes('全部余额正常 ✓'))
  const back = mark(state)
  await page.selectOption('label:has-text("站点") select', 'main1')
  await page.selectOption('label:has-text("用户") select', '0')
  await settle(page, state, back, ['kpi', 'rank'])
  await page.waitForFunction(() => document.querySelector('[data-testid="rank-table"]')?.textContent?.includes('claude-备线'))
  return JSON.stringify(last(state, 'kpi').params)
})

await check('AC-14 KPI 请求失败：保留数值、显示错误、重试恢复', async () => {
  const before = await kpiTiles(page)
  state.fail.kpi = 1
  await page.click('[data-testid="dash-filter"] button:has-text("刷新")')
  const banner = page.locator('[role="alert"]', { hasText: 'KPI 加载失败：上游超时' })
  await banner.waitFor()
  assert.deepEqual(await kpiTiles(page), before, 'KPI values cleared on error')
  await shot(page, 'dashboard-pc-error')
  await banner.locator('button:has-text("重试")').click()
  await banner.waitFor({ state: 'detached' })
  assert.deepEqual(await kpiTiles(page), before)
})

await check('AC-14 排行请求失败：保留排行、显示错误、重试恢复', async () => {
  const before = await rankRows(page)
  state.fail.rank = 1
  await page.click('[data-testid="dash-filter"] button:has-text("刷新")')
  const banner = page.locator('[role="alert"]', { hasText: '排行加载失败：上游超时' })
  await banner.waitFor()
  assert.deepEqual(await rankRows(page), before, 'rank rows cleared on error')
  await banner.locator('button:has-text("重试")').click()
  await banner.waitFor({ state: 'detached' })
})

await check('AC-14 切维度时请求失败：不把上一维度的排行显示在新维度下，重试后显示新维度', async () => {
  state.fail.rank = 1
  await tab(page, '分析维度', '令牌维度').click()
  const banner = page.locator('[role="alert"]', { hasText: '排行加载失败：上游超时' })
  await banner.waitFor()
  assert.ok((await page.locator('main').innerText()).includes('令牌维度 · 排行'))
  assert.equal(await page.locator('[data-testid="rank-table"]').count(), 0, 'previous dimension rows shown under the new title')
  await banner.locator('button:has-text("重试")').click()
  await page.waitForFunction(() => document.querySelector('[data-testid="rank-table"]')?.textContent?.includes('prod-key'))
  assert.deepEqual(await rankHeaders(page), ['名次', '令牌', '消耗金额', '错误', '成功率'])
  await tab(page, '分析维度', '渠道维度').click()
  await page.waitForFunction(() => document.querySelector('[data-testid="rank-table"]')?.textContent?.includes('claude-备线'))
})

await check('AC-14 用户余额请求失败：卡片保留旧列表并提示，另一张卡不受影响，重试恢复', async () => {
  const user = card(page, '用户余额')
  const before = await user.locator('[data-testid="alert-item"]').allInnerTexts()
  state.fail.watches = 1
  await page.click('[data-testid="dash-filter"] button:has-text("刷新")')
  const notice = user.locator('[role="alert"]', { hasText: '刷新失败：上游超时' })
  await notice.waitFor()
  assert.deepEqual(await user.locator('[data-testid="alert-item"]').allInnerTexts(), before)
  assert.equal(await card(page, '渠道余额').locator('[data-testid="alert-item"]').count(), 6)
  await notice.locator('button:has-text("重试")').click()
  await notice.waitFor({ state: 'detached' })
})

const pcErrors = pc.errors.filter((item) => !item.includes('Failed to load resource'))
await check('控制台无脚本错误', async () => {
  assert.deepEqual(pcErrors, [])
})

await check('余额卡链接在外壳内跳转（hash 变化、无 iframe、可后退）', async () => {
  await card(page, '渠道余额').locator('a', { hasText: '余额监控' }).click()
  await page.waitForFunction((hash) => window.location.hash === hash, `#${encodeURIComponent('/f/datasource/monitor')}`)
  assert.equal((await activeNav(page)).trim(), '渠道余额监控')
  assert.equal(await page.locator('main iframe').count(), 0)
  await page.goBack()
  await page.waitForSelector('h1:has-text("渠道健康")')
  await page.waitForFunction(() => document.querySelector('main')?.textContent?.includes('claude-备线'))
  await card(page, '用户余额').locator('a', { hasText: '用户余额' }).click()
  await page.waitForFunction((hash) => window.location.hash === hash, `#${encodeURIComponent('/f/userbalance/')}`)
  assert.equal((await activeNav(page)).trim(), '用户余额监控')
  assert.equal(await page.locator('main iframe').count(), 0)
  return page.url()
})
await pc.context.close()

await check('AC-10 390px：分区切换、卡片排行、指标切换可见、无横向溢出', async () => {
  const mobile = await openPage(viewports.mobile)
  const p = mobile.page
  const views = p.locator('[role="tablist"][aria-label="渠道健康视图"] button')
  assert.deepEqual((await views.allInnerTexts()).map((text) => text.replace(/\s+/g, '')), ['排行榜', '概览', '告警10·部分不可用'])
  assert.equal(await tab(p, '渠道健康视图', '排行榜').getAttribute('aria-selected'), 'true')
  assert.equal(await p.locator('main table').count(), 0, 'ranking should render as cards')
  assert.equal(await p.locator('[data-testid="rank-cards"] > div').count(), 15)
  assert.equal(await p.locator('[data-testid="kpis"]').count(), 0, 'KPI hidden in the ranking view')
  assert.equal(await p.locator('[data-testid="alert-list"]').count(), 0, 'alert cards hidden in the ranking view')
  const metric = p.locator('[role="tablist"][aria-label="排行指标"]')
  assert.equal(await metric.isVisible(), true, 'metric switch hidden on mobile')
  const metricWidths = await metric.locator('button').evaluateAll((els) => els.map((el) => Math.round(el.getBoundingClientRect().width)))
  assert.ok(Math.max(...metricWidths) - Math.min(...metricWidths) <= 2, `metric options not equal width: ${metricWidths}`)
  const firstCard = (await p.locator('[data-testid="rank-cards"] > div').first().innerText()).replace(/\s+/g, ' ')
  assert.equal(firstCard, '1 claude-备线 7 $100.00 错误 0 · 成功率 100.0%')
  assert.ok((await overflow(p)) <= 0, `ranking overflow ${await overflow(p)}px`)
  const filter = await p.locator('main').innerText()
  assert.ok(filter.includes('站点') && filter.includes('近30天') && filter.includes('全部用户'), 'filter bar should stay visible')
  await settledTab(p, '渠道健康视图')
  await shot(p, 'dashboard-mobile-ranking', { fullPage: true })

  await p.evaluate(() => window.scrollTo(0, 900))
  await p.waitForTimeout(100)
  const sticky = await p.evaluate(() => ({
    tabs: Math.round(document.querySelector('[role="tablist"][aria-label="渠道健康视图"]').getBoundingClientRect().top),
    bar: Math.round(document.querySelector('main > div.sticky').getBoundingClientRect().bottom),
  }))
  assert.equal(sticky.tabs, sticky.bar, `view tabs should stick right below the shell top bar: ${JSON.stringify(sticky)}`)
  await p.evaluate(() => window.scrollTo(0, 0))
  await p.locator('[data-testid="rank-cards"] > div button').first().click()
  await p.locator('[data-testid="drill"]').waitFor()
  assert.ok((await overflow(p)) <= 0, `drill overflow ${await overflow(p)}px`)

  const from = mark(mobile.state)
  await tab(p, '渠道健康视图', '概览').click()
  assert.equal(await p.locator('[data-testid="kpis"] .kpi').count(), 5)
  assert.equal(await p.locator('[data-testid="rank-cards"]').count(), 0)
  assert.ok((await overflow(p)) <= 0, `overview overflow ${await overflow(p)}px`)
  await settledTab(p, '渠道健康视图')
  await shot(p, 'dashboard-mobile-overview', { fullPage: true })

  await tab(p, '渠道健康视图', '告警').click()
  assert.equal(await p.locator('[data-testid="alert-list"]').count(), 2)
  assert.ok((await overflow(p)) <= 0, `alerts overflow ${await overflow(p)}px`)
  await settledTab(p, '渠道健康视图')
  await shot(p, 'dashboard-mobile-alerts', { fullPage: true })
  await p.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight))
  await shot(p, 'dashboard-mobile-alerts-bottom')
  const covered = await p.evaluate(() => {
    const bar = document.querySelector('nav[aria-label="常用入口"]')?.getBoundingClientRect()
    const cards = [...document.querySelectorAll('[data-testid="alert-list"]')]
    const lastCard = cards.at(-1)?.closest('section')?.getBoundingClientRect()
    return bar && lastCard ? lastCard.bottom - bar.top : 0
  })
  assert.ok(covered <= 0, `last alert card hidden ${covered}px behind the bottom tab bar`)
  await p.waitForTimeout(300)
  assert.deepEqual(counts(mobile.state, from), {}, 'switching mobile views must not send requests')

  const errors = mobile.errors.filter((item) => !item.includes('Failed to load resource'))
  await mobile.context.close()
  assert.deepEqual(errors, [], 'mobile console errors')
  return `overflow ≤ 0 in 3 views`
})

await browser.close()
process.exitCode = await writeResults('dashboard')
