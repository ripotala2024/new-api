// 模型测试（/f/modeltest/）前后端契约与本地数据结构。
// 铁律 8：URL 与 SK 仅存在于运行时请求入参，严禁写入任何持久化存储或结果记录。

export const MODELTEST_API = '/f/modeltest/api'
export const MODELTEST_NAV_ID = 'modeltest'
export const READONLY_TITLE = '只读权限，无法操作'

export type TestMode = 'text' | 'image'

export type ProtocolOption = readonly [value: string, label: string]

export const MODE_OPTIONS: ReadonlyArray<readonly [TestMode, string]> = [
  ['text', '文本'],
  ['image', '画图'],
]

export const PROTOCOLS_BY_MODE: Record<TestMode, ReadonlyArray<ProtocolOption>> = {
  text: [
    ['openai-chat', 'OpenAI Chat'],
    ['openai-responses', 'OpenAI Responses'],
    ['claude-messages', 'Claude Messages'],
    ['gemini-content', 'Gemini GenerateContent'],
  ],
  image: [
    ['openai-images', 'OpenAI Images'],
    ['gemini-image', 'Gemini 图片生成'],
    ['minimax-image', 'MiniMax Image'],
  ],
}

export type CatalogModel = {
  name: string
  mode: TestMode
  protocol: string
}

export type CatalogCategory = {
  key: string
  label: string
  models: CatalogModel[]
}

export type CatalogResponse = {
  categories?: CatalogCategory[]
}

export type BuiltinPromptTemplate = {
  title: string
  desc?: string
  prompt: string
  answer?: string
}

export type BuiltinPromptCategory = {
  name: string
  templates?: BuiltinPromptTemplate[]
}

export type PromptsResponse = {
  categories?: BuiltinPromptCategory[]
}

export type CustomTemplate = {
  id: number
  name: string
  category: string
  prompt: string
  params: string
  expect: string
  sort: number
  created_at: number
}

export type TemplatesResponse = {
  templates?: CustomTemplate[]
}

export type TemplateItem = {
  key: string
  builtin: boolean
  id?: number
  category: string
  title: string
  desc: string
  prompt: string
  answer: string
  params: string
  sort: number
}

export type TemplateCategoryGroup = {
  name: string
  items: TemplateItem[]
}

export type RunRequest = {
  url: string
  sk: string
  model: string
  mode: TestMode
  protocol: string
  prompt: string
  answer: string
}

export type TestResult = {
  model: string
  ok: boolean
  content?: string
  image_url?: string
  verdict?: 'pass' | 'fail' | ''
  latency_ms: number
  status: number
  err?: string
}

export type RunResponse = {
  results?: TestResult[]
  total?: number
  passed?: number
}

// 单次测试展示记录（仅内存持有，严禁包含 url / sk 字段）。
export type RunRecord = {
  id: number
  ranAt: string
  model: string
  mode: TestMode
  protocol: string
  prompt: string
  answer: string
  total: number
  passed: number
  results: TestResult[]
}

const CATEGORY_COLORS_BY_KEY: Record<string, string> = {
  gpt: '#16a34a',
  claude: '#9333ea',
  gemini: '#ea580c',
  deepseek: '#0891b2',
  kimi: '#0e7490',
  glm: '#7c3aed',
  qwen: '#d97706',
  minimax: '#dc2626',
  doubao: '#be123c',
  hunyuan: '#0369a1',
  img: '#2563eb',
}

const CATEGORY_COLORS_BY_LABEL: Record<string, string> = {
  GPT: '#16a34a',
  'GPT 系': '#16a34a',
  Claude: '#9333ea',
  'Claude 系': '#9333ea',
  Gemini: '#ea580c',
  'Gemini 系': '#ea580c',
  DeepSeek: '#0891b2',
  Kimi: '#0e7490',
  'GLM / 智谱': '#7c3aed',
  通义千问: '#d97706',
  MiniMax: '#dc2626',
  豆包: '#be123c',
  混元: '#0369a1',
  画图: '#2563eb',
}

export function categoryColor(key: string, label: string): string {
  return CATEGORY_COLORS_BY_KEY[key] ?? CATEGORY_COLORS_BY_LABEL[label] ?? '#126f68'
}

export function resolveProtocol(mode: TestMode, preferred?: string): string {
  const choices = PROTOCOLS_BY_MODE[mode] ?? PROTOCOLS_BY_MODE.text
  if (preferred && choices.some(([value]) => value === preferred)) {
    return preferred
  }
  return choices[0][0]
}

export function protocolLabel(protocol: string): string {
  for (const list of Object.values(PROTOCOLS_BY_MODE)) {
    const found = list.find(([value]) => value === protocol)
    if (found) return found[1]
  }
  return protocol
}

export function mergeTemplates(
  builtinCategories: BuiltinPromptCategory[],
  customTemplates: CustomTemplate[],
): TemplateCategoryGroup[] {
  const groups: TemplateCategoryGroup[] = builtinCategories.map((cat) => ({
    name: cat.name,
    items: (cat.templates ?? []).map((tpl, index) => ({
      key: `builtin:${cat.name}#${index}`,
      builtin: true,
      category: cat.name,
      title: tpl.title,
      desc: tpl.desc ?? '',
      prompt: tpl.prompt ?? '',
      answer: tpl.answer ?? '',
      params: '',
      sort: 0,
    })),
  }))

  for (const tpl of customTemplates) {
    const categoryName = tpl.category.trim() || '自定义'
    let group = groups.find((item) => item.name === categoryName)
    if (!group) {
      group = { name: categoryName, items: [] }
      groups.push(group)
    }
    group.items.push({
      key: `custom:${tpl.id}`,
      builtin: false,
      id: tpl.id,
      category: categoryName,
      title: tpl.name,
      desc: '',
      prompt: tpl.prompt ?? '',
      answer: tpl.expect ?? '',
      params: tpl.params ?? '',
      sort: tpl.sort ?? 0,
    })
  }

  return groups
}
