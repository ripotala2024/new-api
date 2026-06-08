// 主站 channels.type → 中文名
// 数据范围：基于实际 DB 中存在的 type 值（type 1/14/17/24/43），其它返回兜底
// 完整映射见主站 constant/channel.go ChannelTypeNames（英文）
const TYPE_NAMES: Record<number, string> = {
  1: 'OpenAI',
  3: 'Azure OpenAI',
  14: 'Anthropic',
  17: '阿里通义',
  24: 'Google Gemini',
  25: 'Moonshot',
  33: 'AWS Bedrock',
  41: 'Vertex AI',
  43: 'DeepSeek',
  45: '火山方舟',
  48: 'xAI',
}

export function channelTypeName(typeRaw: number | undefined | null): string {
  if (typeRaw == null) return '-'
  return TYPE_NAMES[typeRaw] ?? `类型 ${typeRaw}`
}
