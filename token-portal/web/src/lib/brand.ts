/**
 * 品牌信息集中在此，便于整体替换。
 *
 * logo 目前是内置 SVG 几何标识（见 components/Logo.tsx）。若有正式 logo 文件，
 * 放到 web/public/ 并把 Logo.tsx 换成 <img>，其余文案不必改动。
 */
export const BRAND = {
  /** 服务提供商名称，用于页面主标题与 document.title */
  company: '灵妙大模型服务平台',
  /** 短名，用于空间有限处（如控制台顶栏） */
  short: '灵妙',
  /** 门户产品名（壳顶栏 / 登录标题） */
  product: '令牌服务中心',
  /** 登录右侧副文案、document 叙事 */
  tagline: '用令牌登录，进入配套服务',
  /** 登录左侧封面主标题（可含换行，用 \n 分段） */
  heroTitle: '令牌配套服务\n一站到达',
  /** 登录左侧封面副文案 */
  heroSubtitle: '无需账号体系。粘贴 API 令牌即可进入服务中心：查询额度与日志，并打开扩展服务。',
} as const;

/** 品牌主色，取自 logo 的紫色调，与 antd colorPrimary 保持一致 */
export const BRAND_COLORS = {
  primary: '#6d3bef',
  primaryDeep: '#3b1d8f',
  accent: '#b07cff',
} as const;
