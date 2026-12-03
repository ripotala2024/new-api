// AC-11：未迁移的旧页面外观不变。对比改动前（OPS_BASELINE_URL）与改动后（OPS_BASE_URL）两个实例，
// 两个实例使用同一份数据副本。直接访问按相同视口截图；iframe 内按相同 iframe 尺寸截图：
// 新外壳侧栏 236px、根字号 14px，旧外壳侧栏 240px、根字号 16px 且 iframe 被侧栏撑高，
// 1440×900 下旧 iframe 为 1168×1055，新外壳用 1432×1139 视口得到同样尺寸。
// pngjs / pixelmatch 与 playwright-core 一样由 OPS_BROWSER_MODULE_DIR 提供。
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { readFile } from 'node:fs/promises'
import path from 'node:path'
import { artifactDir, check, launch, newPage, readAdminCredentials, writeResults } from './lib.mjs'

const require = createRequire(path.join(process.env.OPS_BROWSER_MODULE_DIR || process.cwd(), 'package.json'))
const { PNG } = require('pngjs')
const pixelmatch = require('pixelmatch')

const newURL = (process.env.OPS_BASE_URL || '').replace(/\/$/, '')
const oldURL = (process.env.OPS_BASELINE_URL || '').replace(/\/$/, '')
assert.ok(newURL && oldURL, 'OPS_BASE_URL and OPS_BASELINE_URL are required')

const credentials = await readAdminCredentials()
const browser = await launch()

async function capture(base, name, { viewport, url, frame = false, loggedIn = true }) {
  const { context, page } = await newPage(browser, viewport)
  if (loggedIn) {
    await page.goto(`${base}/login`)
    await page.fill('input[name="user"]', credentials.user)
    await page.fill('input[name="password"]', credentials.password)
    await Promise.all([page.waitForURL((u) => !u.pathname.startsWith('/login')), page.click('button[type="submit"]')])
  }
  const file = path.join(artifactDir, `${name}.png`)
  if (frame) {
    await page.goto(`${base}/app/#${encodeURIComponent(url)}`)
    const iframe = page.locator('section.ops-frame iframe')
    await iframe.waitFor()
    await page.waitForFunction(() => document.querySelector('section.ops-frame iframe')?.contentDocument?.readyState === 'complete')
    await page.waitForLoadState('networkidle')
    await page.waitForTimeout(1200)
    await iframe.screenshot({ path: file, animations: 'disabled' })
  } else {
    await page.goto(`${base}${url}`)
    await page.waitForLoadState('networkidle')
    await page.waitForTimeout(1200)
    await page.screenshot({ path: file, animations: 'disabled' })
  }
  await context.close()
  return file
}

// dynamic：只含动态数据的矩形 [x0, y0, x1, y1]（旧页顶栏时钟），差异落在其中不计。
async function diff(a, b, out, dynamic = []) {
  const left = PNG.sync.read(await readFile(a))
  const right = PNG.sync.read(await readFile(b))
  assert.equal(`${left.width}x${left.height}`, `${right.width}x${right.height}`, 'screenshot size differs')
  const result = new PNG({ width: left.width, height: left.height })
  const changed = pixelmatch(left.data, right.data, result.data, left.width, left.height, { threshold: 0.1 })
  await import('node:fs').then((fs) => fs.writeFileSync(out, PNG.sync.write(result)))
  let outside = 0
  for (let y = 0; y < left.height; y += 1) {
    for (let x = 0; x < left.width; x += 1) {
      const i = (y * left.width + x) * 4
      const marked = result.data[i] === 255 && result.data[i + 1] === 0 && result.data[i + 2] === 0
      if (!marked) continue
      if (!dynamic.some(([x0, y0, x1, y1]) => x >= x0 && x <= x1 && y >= y0 && y <= y1)) outside += 1
    }
  }
  return { changed, outside }
}

const cases = [
  { name: 'login-pc', url: '/login', viewport: { width: 1440, height: 900 }, loggedIn: false },
  { name: 'channel-direct-pc', url: '/f/channel/', viewport: { width: 1440, height: 900 }, dynamic: [[1230, 0, 1440, 60]] },
  { name: 'channel-direct-mobile', url: '/f/channel/', viewport: { width: 390, height: 844 } },
  { name: 'datasource-direct-pc', url: '/f/datasource/', viewport: { width: 1440, height: 900 }, dynamic: [[1230, 0, 1440, 60]] },
  { name: 'sqltpl-direct-pc', url: '/f/sqltpl/', viewport: { width: 1440, height: 900 }, dynamic: [[1230, 0, 1440, 60]] },
  { name: 'channel-frame-pc', url: '/f/channel/', frame: true, viewport: { width: 1440, height: 900 }, newViewport: { width: 1432, height: 1139 } },
  { name: 'sqltpl-frame-pc', url: '/f/sqltpl/', frame: true, viewport: { width: 1440, height: 900 }, newViewport: { width: 1432, height: 1139 } },
]

for (const item of cases) {
  await check(`AC-11 ${item.name}`, async () => {
    const before = await capture(oldURL, `${item.name}.before`, item)
    const after = await capture(newURL, `${item.name}.after`, { ...item, viewport: item.newViewport ?? item.viewport })
    const { changed, outside } = await diff(before, after, path.join(artifactDir, `${item.name}.diff.png`), item.dynamic)
    assert.equal(outside, 0, `${outside} pixels differ outside dynamic regions`)
    return changed ? `${changed} pixels differ, all inside dynamic regions (clock)` : '0 pixels differ'
  })
}

await browser.close()
process.exitCode = await writeResults('legacy-visual')
