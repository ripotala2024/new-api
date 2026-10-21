import { defineConfig } from 'vitepress'
import lingmiao from '../sites/lingmiao.config'
import { resolvePlaceholders } from '../sites/_schema'
import { replaceAll } from '../scripts/replace'

const RAW = process.env.SITE_BUILD === 'raw'
const ph = resolvePlaceholders(lingmiao)
// raw 模式：字段保留占位符字面量；非 raw：用默认站真实值填充
const v = (placeholder: string, fallback: string) => (RAW ? placeholder : (ph[placeholder] ?? fallback))

export default defineConfig({
  lang: 'zh-CN',
  title: v('__SITE_NAME__', '灵妙AI聚合网关'),
  description: v('__SITE_DESC__', 'AI API 网关使用指南'),
  head: [['link', { rel: 'icon', href: '/favicon.ico' }]],

  // 占位符链接（如 [控制台](__CONSOLE_URL__)）非内部路径，跳过死链校验
  ignoreDeadLinks: [/__[A-Z_]+__/],

  // 非 raw 模式：在 .md 源码编译前用默认站真实值替换占位符，
  // 使 dev 预览、单站 build 的 HTML 与 SPA 客户端 js chunk 都是真实值。
  // raw 模式：不注册插件，保留占位符供 build-sites.ts 逐站替换。
  vite: {
    plugins: RAW ? [] : [{
      name: 'fill-site-placeholders',
      enforce: 'pre' as const,
      transform(code: string, id: string) {
        if (!id.endsWith('.md')) return null
        return replaceAll(code, ph)
      },
    }],
  },

  locales: {
    root: {
      label: '简体中文',
      lang: 'zh-CN',
    },
    // en: {
    //   label: 'English',
    //   lang: 'en-US',
    //   link: '/en/',
    // },
  },

  themeConfig: {
    logo: '/logo.png',

    nav: [
      { text: '首页', link: '/' },
      { text: '使用指南', link: '/guide/welcome' },
      { text: '工具配置', link: '/tools/claude-code/windows' },
      { text: 'API 文档', link: '/api/overview' },
      { text: '省 Token 专题', link: '/token-saving/' },
      { text: 'FAQ', link: '/faq/common-errors' },
    ],

    sidebar: [
      {
        text: '快速开始',
        collapsed: false,
        items: [
          { text: '欢迎使用', link: '/guide/welcome' },
          { text: '什么是 API 中转站', link: '/guide/what-is-relay' },
          { text: '快速上手', link: '/guide/quickstart' },
        ],
      },
      {
        text: '使用指南',
        collapsed: false,
        items: [
          { text: '注册账号', link: '/guide/registration' },
          { text: '创建 API Key', link: '/guide/create-key' },
          { text: '令牌设置说明', link: '/guide/token-settings' },
          { text: '充值与额度', link: '/guide/recharge' },
          { text: '支持的模型列表', link: '/guide/models' },
          { text: '大客户专属服务', link: '/guide/enterprise' },
        ],
      },
      {
        text: 'AI 编程工具配置',
        collapsed: false,
        items: [
          {
            text: 'Claude Code',
            collapsed: true,
            items: [
              { text: '国内使用指南', link: '/guide/claude-code-cn' },
              { text: 'Windows', link: '/tools/claude-code/windows' },
              { text: 'macOS', link: '/tools/claude-code/macos' },
              { text: 'Linux', link: '/tools/claude-code/linux' },
              { text: 'VSCode 插件', link: '/tools/claude-code/vscode' },
            ],
          },
          {
            text: 'Codex',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/codex/windows' },
              { text: 'macOS', link: '/tools/codex/macos' },
              { text: 'Linux', link: '/tools/codex/linux' },
              { text: 'VSCode 插件', link: '/tools/codex/vscode' },
            ],
          },
          {
            text: 'Gemini CLI',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/gemini-cli/windows' },
              { text: 'macOS', link: '/tools/gemini-cli/macos' },
              { text: 'Linux', link: '/tools/gemini-cli/linux' },
            ],
          },
          {
            text: 'OpenCode',
            collapsed: true,
            items: [
              { text: 'Windows', link: '/tools/opencode/windows' },
              { text: 'macOS', link: '/tools/opencode/macos' },
              { text: 'Linux', link: '/tools/opencode/linux' },
            ],
          },
        ],
      },
      {
        text: 'API 接口文档',
        collapsed: false,
        items: [
          { text: '接口概览', link: '/api/overview' },
          {
            text: 'OpenAI 协议',
            collapsed: true,
            items: [
              { text: '聊天补全', link: '/api/openai/chat' },
              { text: 'Responses API', link: '/api/openai/responses' },
              { text: '图像生成', link: '/api/openai/images' },
            ],
          },
          {
            text: 'Anthropic 协议',
            collapsed: true,
            items: [
              { text: 'Messages', link: '/api/anthropic/messages' },
            ],
          },
          {
            text: 'Gemini 协议',
            collapsed: true,
            items: [
              { text: 'generateContent', link: '/api/gemini/generate' },
            ],
          },
        ],
      },
      {
        text: '省 Token 专题',
        collapsed: false,
        items: [
          { text: '专题总览', link: '/token-saving/' },
          { text: '不靠插件的省 Token 习惯', link: '/token-saving/habits' },
          { text: '成本核算与实测方法', link: '/token-saving/measurement' },
          { text: '工具横向对比', link: '/token-saving/tools-comparison' },
          { text: 'rtk（Rust Token Killer）', link: '/token-saving/rtk' },
          { text: 'context-mode', link: '/token-saving/context-mode' },
        ],
      },
      {
        text: '第三方应用接入',
        collapsed: true,
        items: [
          { text: 'CherryStudio', link: '/apps/cherry-studio' },
          { text: 'NextChat', link: '/apps/next-chat' },
          { text: 'Lobe Chat', link: '/apps/lobe-chat' },
        ],
      },
      {
        text: '环境安装指南',
        collapsed: true,
        items: [
          { text: 'Node.js 安装', link: '/env/nodejs' },
          { text: 'Python 环境配置', link: '/env/python' },
        ],
      },
      {
        text: '常见问题',
        collapsed: true,
        items: [
          { text: '常见报错与排查', link: '/faq/common-errors' },
          { text: '疑难杂症', link: '/faq/troubleshooting' },
        ],
      },
    ],

    outline: { level: [2, 3], label: '本页目录' },

    search: {
      provider: 'local',
      options: {
        translations: {
          button: { buttonText: '搜索文档', buttonAriaLabel: '搜索文档' },
          modal: {
            noResultsText: '无法找到相关结果',
            resetButtonTitle: '清除查询条件',
            footer: { selectText: '选择', navigateText: '切换' },
          },
        },
      },
    },

    docFooter: { prev: '上一页', next: '下一页' },
    lastUpdatedText: '最后更新',
    returnToTopLabel: '返回顶部',
    darkModeSwitchLabel: '外观',
    sidebarMenuLabel: '菜单',

    footer: {
      message: v('__FOOTER_MSG__', 'AI API Gateway Documentation'),
      copyright: v('__COPYRIGHT__', `Copyright © ${new Date().getFullYear()}`) +
        (RAW ? '__ICP__' : ph['__ICP__']),
    },
  },
})
