export function replaceAll(text: string, map: Record<string, string>): string {
  let out = text
  for (const [ph, val] of Object.entries(map)) {
    out = out.split(ph).join(val)
  }
  return out
}

// 只检测「我们自己定义的」占位符残留，忽略 VitePress/Vue/Rollup 的内部占位符
// （如 __PURE__ / __VP_HASH_MAP__ / __VUE__），这些是框架正常产物。
export function findResidual(text: string, knownPlaceholders: string[]): string[] {
  const left = knownPlaceholders.filter((ph) => text.includes(ph))
  return [...new Set(left)]
}
