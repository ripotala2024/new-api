const RESIDUAL_RE = /__[A-Z][A-Z_]*[A-Z]__|__[A-Z]__/g

export function replaceAll(text: string, map: Record<string, string>): string {
  let out = text
  for (const [ph, val] of Object.entries(map)) {
    out = out.split(ph).join(val)
  }
  return out
}

export function findResidual(text: string): string[] {
  const found = text.match(RESIDUAL_RE)
  if (!found) return []
  return [...new Set(found)]
}
