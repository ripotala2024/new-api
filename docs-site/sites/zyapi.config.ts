import type { SiteConfig } from './_schema'

const config: SiteConfig = {
  id: 'zyapi',
  siteName: '灵妙AI聚合网关-智源站',
  description: 'AI API 网关使用指南',
  tagline: '聚合 40+ AI 模型，兼容 OpenAI / Anthropic / Gemini 三大协议，一个 Key 畅享所有模型',
  apiBaseUrl: 'https://zyapi.xmsxb.com',
  consoleUrl: 'https://zyapi.xmsxb.com',
  logo: 'zyapi/logo.png',
  favicon: 'zyapi/favicon.ico',
  footerMessage: 'AI API Gateway Documentation',
  copyright: `Copyright © ${new Date().getFullYear()}`,
  icpBeian: '津ICP备2025027894号-1',
}

export default config
