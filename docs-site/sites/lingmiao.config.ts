import type { SiteConfig } from './_schema'

const config: SiteConfig = {
  id: 'lingmiao',
  siteName: '灵妙AI聚合网关',
  description: 'AI API 网关使用指南',
  tagline: '聚合 40+ AI 模型，兼容 OpenAI / Anthropic / Gemini 三大协议，一个 Key 畅享所有模型',
  apiBaseUrl: 'https://api.lingmiaoai.com',
  consoleUrl: 'https://api.lingmiaoai.com',
  logo: 'lingmiao/logo.png',
  favicon: 'lingmiao/favicon.ico',
  footerMessage: 'AI API Gateway Documentation',
  copyright: `Copyright © ${new Date().getFullYear()}`,
}

export default config
