// 主站登录页地址（浏览器侧 401/403 跳转目标）。
//
// 取值来源：rsbuild.config.ts 经 source.define 注入 import.meta.env.VITE_MAIN_STATION_URL
// （rsbuild 默认只注入 PUBLIC_ 前缀，VITE_ 不会自动进 client，必须显式 define）。
//
// 配置方式：在 web/.env 设置 VITE_MAIN_STATION_URL=...
//   - 本地开发：主站前端在 5173 → http://localhost:5173
//   - 生产：主站单端口（3000/3001）→ 按实际填
//
// fallback 默认 5173 对齐本地开发，未配 .env 时仍可跳转。
export const MAIN_STATION_URL =
  import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:5173'
