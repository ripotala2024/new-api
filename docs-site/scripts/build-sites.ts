#!/usr/bin/env bun
import { $ } from 'bun'
import { readdir, mkdir, rm, cp, readFile, writeFile } from 'node:fs/promises'
import { join, extname } from 'node:path'
import { validateSite, resolvePlaceholders, PLACEHOLDER_MAP, type SiteConfig } from '../sites/_schema'
import { replaceAll, findResidual } from './replace'

const ROOT = join(import.meta.dir, '..')
const DIST = join(ROOT, '.vitepress/dist')
const OUT = join(ROOT, 'dist-sites')
const SITES = join(ROOT, 'sites')
const TEXT_EXT = new Set(['.html', '.js', '.json'])
const KNOWN = Object.keys(PLACEHOLDER_MAP)

async function loadSites(): Promise<SiteConfig[]> {
  const files = (await readdir(SITES)).filter((f) => f.endsWith('.config.ts'))
  const out: SiteConfig[] = []
  for (const f of files) {
    const cfg = (await import(join(SITES, f))).default as Partial<SiteConfig>
    validateSite(cfg)
    out.push(cfg)
  }
  return out
}

async function walkText(dir: string, cb: (p: string) => Promise<void>) {
  for (const e of await readdir(dir, { withFileTypes: true })) {
    const p = join(dir, e.name)
    if (e.isDirectory()) await walkText(p, cb)
    else if (TEXT_EXT.has(extname(e.name))) await cb(p)
  }
}

async function buildSite(cfg: SiteConfig) {
  const dest = join(OUT, cfg.id)
  await rm(dest, { recursive: true, force: true })
  await cp(DIST, dest, { recursive: true })
  const map = resolvePlaceholders(cfg)
  const residuals: string[] = []
  await walkText(dest, async (p) => {
    const src = await readFile(p, 'utf8')
    const out = replaceAll(src, map)
    if (out !== src) await writeFile(p, out)
    const left = findResidual(out, KNOWN)
    if (left.length) residuals.push(`${p}: ${left.join(', ')}`)
  })
  // 覆盖品牌资源
  await cp(join(SITES, 'assets', cfg.logo), join(dest, 'logo.png'))
  await cp(join(SITES, 'assets', cfg.favicon), join(dest, 'favicon.ico'))
  if (residuals.length) {
    throw new Error(`[${cfg.id}] 残留占位符:\n  ${residuals.join('\n  ')}`)
  }
  console.log(`✓ ${cfg.id} → dist-sites/${cfg.id}`)
}

async function main() {
  const args = process.argv.slice(2)
  const all = await loadSites()
  const targets = args.includes('--all') || args.length === 0
    ? all
    : all.filter((s) => args.includes(s.id))
  if (!targets.length) throw new Error(`未匹配到站点: ${args.join(' ')}`)
  // 先设 env 再触发子进程 build，raw 模式保留占位符
  process.env.SITE_BUILD = 'raw'
  await $`bun run build`.cwd(ROOT).env({ ...process.env, SITE_BUILD: 'raw' })
  await mkdir(OUT, { recursive: true })
  for (const cfg of targets) await buildSite(cfg)
  console.log(`完成 ${targets.length} 个站点`)
}

main().catch((e) => { console.error(e.message); process.exit(1) })
