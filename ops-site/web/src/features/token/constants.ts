// ops-site/web/src/features/token/constants.ts
// Token status 常量，与主站 model.Token 和 ops-site/internal/constant 保持一致。
export const TokenStatus = {
  Enabled: 1,
  Disabled: 2,
  Expired: 3,
  Exhausted: 4,
} as const;

export type TokenStatusValue = (typeof TokenStatus)[keyof typeof TokenStatus];
