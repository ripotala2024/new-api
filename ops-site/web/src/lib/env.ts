// 主站地址（独立调试用）。
//
// 同域反代形态（生产默认）下，前端请求走相对 ${BASE_PATH}/api/v1，主站地址由
// ops-site 后端 .env 决定（铁律 #9 寻址归 .env），此值不参与同域主路径。
// 仅在本地非反代直连调试（ops-site:3002 直连主站）时作为绝对地址兜底。
//
// 优先级：localStorage['main_station_url']（登录页选填，覆盖）> VITE 注入 > 默认。
// 用函数而非常量，保证登录后写入的覆盖值能即时生效（常量会在 import 时固化）。
//
// VITE 注入来源：rsbuild.config.ts 经 source.define 注入 import.meta.env.VITE_MAIN_STATION_URL
// （rsbuild 默认只注入 PUBLIC_ 前缀，VITE_ 不会自动进 client，必须显式 define）。
export function getMainStationURL(): string {
  const override = localStorage.getItem('main_station_url')
  if (override) return override
  return import.meta.env.VITE_MAIN_STATION_URL || 'http://localhost:5173'
}

// ops-site 在主站域名下的挂载子路径（同域反代）。
// 资源/路由/API 全部带此前缀，避免与主站 /static、/api 撞车。须与 nginx location 一致。
// 取值来源同上，经 rsbuild source.define 注入。
export const BASE_PATH = import.meta.env.VITE_BASE_PATH || '/ops'
