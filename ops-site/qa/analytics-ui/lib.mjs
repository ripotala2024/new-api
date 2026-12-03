// 分析站风格前端重构的浏览器验收公共工具。
// 依赖不进 ops-site/web：playwright-core 由 OPS_BROWSER_MODULE_DIR 指向的目录提供，
// 浏览器由 CHROME_BIN 指定（与 analytics-site/qa 的做法一致）。
//
// 环境变量：
//   OPS_BASE_URL            被测实例，例如 http://127.0.0.1:3012
//   OPS_ENV_FILE            被测实例使用的 .env，只读取 OPS_ADMIN_USER / OPS_ADMIN_PASSWORD
//   OPS_BROWSER_MODULE_DIR  含 node_modules/playwright-core 的目录
//   CHROME_BIN              Chrome / Chromium 可执行文件
//   OPS_UI_ARTIFACT_DIR     截图与记录输出目录
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import path from 'node:path'

export const baseURL = (process.env.OPS_BASE_URL || 'http://127.0.0.1:3012').replace(/\/$/, '')
export const artifactDir = process.env.OPS_UI_ARTIFACT_DIR || path.resolve('qa-artifacts')

const require = createRequire(path.join(process.env.OPS_BROWSER_MODULE_DIR || process.cwd(), 'package.json'))
const { chromium } = require('playwright-core')

export async function readAdminCredentials() {
  const file = process.env.OPS_ENV_FILE
  assert.ok(file, 'OPS_ENV_FILE is required')
  const text = await readFile(file, 'utf8')
  const values = Object.fromEntries(
    text
      .split('\n')
      .filter((line) => /^[A-Z_]+=/.test(line))
      .map((line) => [line.slice(0, line.indexOf('=')), line.slice(line.indexOf('=') + 1).trim()]),
  )
  assert.ok(values.OPS_ADMIN_USER && values.OPS_ADMIN_PASSWORD, 'admin credentials missing in OPS_ENV_FILE')
  return { user: values.OPS_ADMIN_USER, password: values.OPS_ADMIN_PASSWORD }
}

export async function launch() {
  await mkdir(artifactDir, { recursive: true })
  return chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true, args: ['--no-sandbox'] })
}

export const viewports = {
  pc: { width: 1440, height: 900 },
  mobile: { width: 390, height: 844 },
}

export async function newPage(browser, viewport = viewports.pc) {
  const context = await browser.newContext({ viewport, deviceScaleFactor: 1, locale: 'zh-CN', timezoneId: 'Asia/Shanghai' })
  const page = await context.newPage()
  const errors = []
  page.on('pageerror', (error) => errors.push(String(error)))
  page.on('console', (message) => {
    if (message.type() === 'error') errors.push(message.text())
  })
  return { context, page, errors }
}

export async function login(page, credentials, returnTo = '/app/') {
  await page.goto(`${baseURL}/login?return=${encodeURIComponent(returnTo)}`)
  await page.fill('input[name="user"]', credentials.user)
  await page.fill('input[name="password"]', credentials.password)
  await Promise.all([page.waitForURL((url) => !url.pathname.startsWith('/login')), page.click('button[type="submit"]')])
}

export async function shot(page, name, options = {}) {
  const file = path.join(artifactDir, `${name}.png`)
  await page.screenshot({ path: file, fullPage: false, ...options })
  return file
}

const results = []

export function record(id, status, detail) {
  results.push({ id, status, detail })
  const mark = status === 'PASS' ? 'PASS' : status
  console.log(`${mark.padEnd(7)} ${id} ${detail ?? ''}`)
}

export async function check(id, fn) {
  try {
    const detail = await fn()
    record(id, 'PASS', detail)
  } catch (error) {
    record(id, 'FAIL', error instanceof Error ? error.message.split('\n')[0] : String(error))
  }
}

export async function writeResults(name) {
  const file = path.join(artifactDir, `${name}.json`)
  await writeFile(file, JSON.stringify({ baseURL, at: new Date().toISOString(), results }, null, 2))
  const failed = results.filter((item) => item.status !== 'PASS')
  console.log(`\n${results.length - failed.length}/${results.length} passed → ${file}`)
  return failed.length
}
