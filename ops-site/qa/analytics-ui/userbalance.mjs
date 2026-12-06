// 用户余额监控原生页验收（T-02）：AC-3/4/5/6/7/8/10/13/14/16。
// 页面接口全部拦截并返回模拟数据，写请求只记录，不落库也不访问主站。
import assert from 'node:assert/strict'
import { baseURL, check, launch, login, newPage, readAdminCredentials, shot, viewports, writeResults } from './lib.mjs'
import { delay, json, overrideNavLevel, text, userbalance as fx } from './fixtures.mjs'

const credentials = await readAdminCredentials()
const browser = await launch()

function mockUserBalance(page) {
  const state = { requests: [], failNext: false, forbid: false, writeDelay: 0, empty: false }
  void page.route('**/f/userbalance/api/**', async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    state.requests.push({ method: request.method(), path: url.pathname, params: Object.fromEntries(url.searchParams), body: request.postData() })
    if (url.pathname.endsWith('/api/stations')) return json(route, fx.stations)
    if (url.pathname.endsWith('/api/overview')) {
      if (state.failNext) {
        state.failNext = false
        return json(route, { error: '上游超时' }, 500)
      }
      const data = fx.overview(url.searchParams.get('kind') ?? '')
      if (url.searchParams.get('keyword') === 'zzz') data.items = []
      return json(route, data)
    }
    await delay(state.writeDelay)
    if (state.forbid) return text(route, 'forbidden', 403)
    return json(route, { ok: true, id: 99 })
  })
  return state
}

async function openPage(viewport = viewports.pc, readonly = false) {
  const session = await newPage(browser, viewport)
  if (readonly) await overrideNavLevel(session.page, ['userbalance'], 'read')
  const state = mockUserBalance(session.page)
  await login(session.page, credentials, '/f/userbalance/')
  await session.page.waitForSelector('h1:has-text("用户余额监控")')
  await session.page.waitForSelector('text=监控对象')
  return { ...session, state }
}

const rowText = (page) => page.locator('table tbody tr').allInnerTexts()
const toastText = (page) => page.locator('[role="status"]').last().innerText()

const pc = await openPage()
const { page, state } = pc

await check('AC-5 旧地址重定向到外壳中的原生页面', async () => {
  const url = new URL(page.url())
  assert.equal(url.pathname, '/app/')
  assert.equal(decodeURIComponent(url.hash.slice(1)), '/f/userbalance/')
  assert.equal((await page.locator('aside button[aria-current="page"]').innerText()).trim(), '用户余额监控')
  return url.hash
})

await check('AC-3 原生渲染，内容区没有 iframe', async () => {
  assert.equal(await page.locator('main iframe').count(), 0)
})

await check('AC-4 默认筛选与首个请求参数', async () => {
  const first = state.requests.find((item) => item.path.endsWith('/api/overview'))
  assert.ok(first, 'overview not requested')
  assert.deepEqual(first.params, { kind: 'user', status: '1' })
  return JSON.stringify(first.params)
})

await check('AC-4 站点汇总卡与失败卡', async () => {
  const body = await page.locator('main').innerText()
  assert.match(body, /2\s*用户/)
  assert.match(body, /1\s*额度告警/)
  assert.ok(body.includes('用户 $10.00 · 令牌 $5.00 · 临期 3 天'), 'threshold row')
  assert.ok(body.includes('采集失败：拉取用户失败: timeout'), 'error card')
})

await check('AC-4 表头、默认按剩余额度升序、徽标与分页', async () => {
  const headers = (await page.locator('table thead th').allInnerTexts()).map((value) => value.replace(/[▲▼\s]/g, ''))
  assert.deepEqual(headers, ['对象', '类型', '站点', '剩余额度', '已用', '生效阈值', '过期时间', '状态', '监控'])
  const rows = await rowText(page)
  assert.ok(rows[0].includes('carol') && rows[1].includes('alice') && rows[2].includes('bob'), `order: ${rows.map((r) => r.split('\t')[0]).join(',')}`)
  assert.ok(rows[1].includes('⚠ 额度不足') && rows[1].includes('★ 已监控') && rows[1].includes('已提醒'), 'alice badges')
  assert.ok(rows[0].includes('禁用'), 'carol status name')
  assert.ok((await page.locator('main').innerText()).includes('共 3 个对象 · 第 1 / 1 页'))
  await shot(page, 'userbalance-pc')
})

await check('AC-4 切到仅令牌：临期、已过期、无限额度', async () => {
  await page.selectOption('label:has-text("类型") select', 'token')
  await page.waitForFunction(() => document.querySelector('table tbody')?.textContent?.includes('prod-key'))
  const last = state.requests.filter((item) => item.path.endsWith('/api/overview')).at(-1)
  assert.equal(last.params.kind, 'token')
  const rows = await rowText(page)
  const prod = rows.find((row) => row.includes('prod-key'))
  const old = rows.find((row) => row.includes('old-key'))
  assert.match(prod, /剩 2 天/)
  assert.ok(prod.includes('(覆盖)') && prod.includes('已确认') && prod.includes('临期'), 'prod-key cells')
  assert.ok(old.includes('无限额度') && old.includes('已过期'), 'old-key cells')
})

await check('AC-4 名称回车查询与空结果', async () => {
  await page.fill('label:has-text("名称") input', 'zzz')
  await page.press('label:has-text("名称") input', 'Enter')
  await page.waitForSelector('text=没有匹配的对象')
  const last = state.requests.filter((item) => item.path.endsWith('/api/overview')).at(-1)
  assert.equal(last.params.keyword, 'zzz')
  await page.click('button:has-text("清空")')
  await page.waitForFunction(() => document.querySelector('table tbody')?.textContent?.includes('prod-key'))
})

await check('AC-13 站点下拉只改变 station 参数', async () => {
  const before = state.requests.filter((item) => item.path.endsWith('/api/overview')).at(-1).params
  await page.selectOption('label:has-text("站点") select', 'main1')
  await page.waitForFunction((count) => true, 0)
  await page.waitForTimeout(300)
  const after = state.requests.filter((item) => item.path.endsWith('/api/overview')).at(-1).params
  assert.equal(after.station, 'main1')
  const { station, ...rest } = after
  assert.deepEqual(rest, before)
  await page.selectOption('label:has-text("站点") select', '')
  await page.selectOption('label:has-text("类型") select', 'user')
  await page.waitForFunction(() => document.querySelector('table tbody')?.textContent?.includes('alice'))
  return JSON.stringify(after)
})

await check('AC-7 表单弹窗：点遮罩与 ESC 不关闭，内容保留', async () => {
  const alice = page.locator('table tbody tr', { hasText: 'alice' })
  await alice.locator('button:has-text("阈值…")').click()
  const dialog = page.locator('[role="dialog"]')
  await dialog.waitFor()
  await dialog.locator('label:has-text("覆盖额度阈值") input').fill('3.5')
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await dialog.isVisible(), true, 'form dialog closed')
  assert.equal(await dialog.locator('label:has-text("覆盖额度阈值") input').inputValue(), '3.5')
  await dialog.locator('button[aria-label="关闭"]').click()
  assert.equal(await page.locator('[role="dialog"]').count(), 0)
})

await check('AC-6 移出监控确认框：遮罩与 ESC 无效、危险样式、取消不发请求', async () => {
  const alice = page.locator('table tbody tr', { hasText: 'alice' })
  await alice.locator('button:has-text("阈值…")').click()
  await page.locator('[role="dialog"] button:has-text("移出监控")').click()
  const confirm = page.locator('[role="alertdialog"]')
  await confirm.waitFor()
  assert.ok((await confirm.innerText()).includes('确定把「alice（Alice Chen）」移出监控名单？移出后不再对它告警。'))
  await page.mouse.click(5, 5)
  await page.keyboard.press('Escape')
  assert.equal(await confirm.isVisible(), true, 'confirm closed by overlay/ESC')
  const okBg = await confirm.locator('button:has-text("确认")').evaluate((el) => getComputedStyle(el).backgroundColor)
  assert.equal(okBg, 'oklch(0.586 0.253 17.585)')
  await shot(page, 'userbalance-confirm')
  const deletes = state.requests.filter((item) => item.method === 'DELETE').length
  await confirm.locator('button:has-text("取消")').click()
  await page.waitForTimeout(300)
  assert.equal(state.requests.filter((item) => item.method === 'DELETE').length, deletes)
  await page.locator('[role="dialog"] button:has-text("取消")').click()
})

await check('AC-16 写操作提交中重复点击只发一次', async () => {
  state.writeDelay = 1500
  const bob = page.locator('table tbody tr', { hasText: 'bob' })
  const button = bob.locator('button:has-text("加入监控")')
  await button.click()
  await button.click({ force: true }).catch(() => undefined)
  await page.waitForTimeout(1800)
  const posts = state.requests.filter((item) => item.method === 'POST' && item.path.endsWith('/api/watches'))
  assert.equal(posts.length, 1, `POST count ${posts.length}`)
  assert.deepEqual(JSON.parse(posts[0].body), { station_id: 'main1', kind: 'user', object_id: 12, object_name: 'bob', owner: '' })
  state.writeDelay = 0
  return posts[0].body
})

await check('AC-14 列表请求失败保留数据并可重试', async () => {
  state.failNext = true
  await page.click('button:has-text("刷新")[title="重新拉取全部站点"]')
  await page.waitForSelector('[role="alert"]:has-text("上游超时")')
  assert.ok((await rowText(page)).some((row) => row.includes('alice')), 'rows cleared on error')
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.waitForSelector('[role="alert"]', { state: 'detached' })
})

await check('AC-13 切换站点后请求失败：不再显示上一组条件的数据', async () => {
  state.failNext = true
  await page.selectOption('label:has-text("站点") select', 'main1')
  await page.waitForSelector('[role="alert"]:has-text("上游超时")')
  assert.equal(await page.locator('table tbody tr').count(), 0, 'rows of the previous station still shown')
  await page.locator('[role="alert"] button:has-text("重试")').click()
  await page.waitForFunction(() => document.querySelector('table tbody')?.textContent?.includes('alice'))
  await page.selectOption('label:has-text("站点") select', '')
  await page.waitForFunction(() => document.querySelector('table tbody')?.textContent?.includes('carol'))
})

await check('AC-14 写请求 403 提示原因且数据不变', async () => {
  state.forbid = true
  const before = await rowText(page)
  await page.locator('table tbody tr', { hasText: 'bob' }).locator('button:has-text("加入监控")').click()
  await page.waitForFunction(() => [...document.querySelectorAll('[role="status"]')].some((el) => el.textContent?.includes('加入失败')))
  assert.ok((await toastText(page)).includes('加入失败：当前账号没有执行该操作的权限（403）'))
  assert.deepEqual(await rowText(page), before)
  state.forbid = false
})

await check('控制台无脚本错误', async () => {
  assert.deepEqual(pc.errors.filter((item) => !item.includes('Failed to load resource')), [])
})
await pc.context.close()

await check('AC-8 只读账号：写控件全部禁用', async () => {
  const ro = await openPage(viewports.pc, true)
  const buttons = ro.page.locator('main button', { hasText: /配置阈值|加入监控|阈值…|🔕/ })
  const count = await buttons.count()
  assert.ok(count > 0)
  for (let i = 0; i < count; i += 1) assert.equal(await buttons.nth(i).isDisabled(), true, `button ${i} enabled`)
  assert.ok((await ro.page.locator('main').innerText()).includes('当前账号对本页只有查看权限'))
  await ro.context.close()
  return `${count} write controls disabled`
})

await check('AC-10 390px：卡片列表、筛选折叠、无横向溢出', async () => {
  const mobile = await openPage(viewports.mobile)
  const p = mobile.page
  assert.equal(await p.locator('main table').count(), 0, 'table should render as cards')
  const balances=await p.locator('main [data-balance-tone]').evaluateAll(nodes=>nodes.map(el=>({tone:el.dataset.balanceTone,color:getComputedStyle(el).color,fill:getComputedStyle(el).webkitTextFillColor})))
  assert.ok(balances.length>0,'mobile card balance colors missing')
  for(const balance of balances){const expected=balance.tone==='bad'?'rgb(225, 29, 72)':'rgb(5, 150, 105)';assert.equal(balance.color,expected);assert.equal(balance.fill,expected)}
  assert.equal(await p.locator('label:has-text("类型") select').count(), 0, 'filters should start collapsed')
  await p.click('button:has-text("筛选条件")')
  await p.locator('label:has-text("类型") select').waitFor()
  await p.locator('button:has-text("详情")').first().click()
  const overflow = await p.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  assert.ok(overflow <= 0, `horizontal overflow ${overflow}px`)
  await shot(p, 'userbalance-mobile', { fullPage: true })
  await mobile.context.close()
})

await browser.close()
process.exitCode = await writeResults('userbalance')
