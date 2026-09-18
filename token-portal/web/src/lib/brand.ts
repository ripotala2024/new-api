/**
 * 品牌信息：默认值 + 运行时由 GET /api/brand 覆盖。
 * 业务站差异通过服务端 TP_BRAND_* 环境变量配置，不改前端包。
 */

export type BrandInfo = {
  company: string;
  short: string;
  product: string;
  tagline: string;
  heroTitle: string;
  heroSubtitle: string;
  /** 页脚 © 后主体 */
  copyright: string;
  /** 常见问题原型或文档页面地址（iframe 打开） */
  faqUrl: string;
};

/** 与后端 defaultBrand 对齐；接口失败时仍可用 */
export const DEFAULT_BRAND: BrandInfo = {
  company: '灵妙大模型服务平台',
  short: '灵妙',
  product: '令牌服务中心',
  tagline: '用令牌登录，进入配套服务',
  heroTitle: '令牌配套服务\n一站到达',
  heroSubtitle:
    '无需账号体系。粘贴 API 令牌即可进入服务中心：查询额度与日志，并打开扩展服务。',
  copyright: '灵妙大模型服务平台',
  faqUrl: 'https://website.lingmiaoai.com/projects/portal/faq/faq.html',
};

/** 可变单例：applyBrand 后全站读到新值 */
export let BRAND: BrandInfo = { ...DEFAULT_BRAND };

/** 用接口结果覆盖；缺字段保留当前值 */
export function applyBrand(partial: Partial<BrandInfo>): void {
  BRAND = {
    company: partial.company?.trim() || BRAND.company,
    short: partial.short?.trim() || BRAND.short,
    product: partial.product?.trim() || BRAND.product,
    tagline: partial.tagline?.trim() || BRAND.tagline,
    heroTitle: partial.heroTitle ?? BRAND.heroTitle,
    heroSubtitle: partial.heroSubtitle ?? BRAND.heroSubtitle,
    copyright: partial.copyright?.trim() || BRAND.copyright || BRAND.company,
    faqUrl: partial.faqUrl?.trim() || BRAND.faqUrl,
  };
  // 同步浏览器标签
  document.title = `${BRAND.product} · ${BRAND.company}`;
  const meta = document.querySelector('meta[name="description"]');
  if (meta) {
    meta.setAttribute('content', `${BRAND.company} — ${BRAND.product}`);
  }
}

/** 品牌主色，取自 logo 的紫色调，与 antd colorPrimary 保持一致 */
export const BRAND_COLORS = {
  primary: '#6d3bef',
  primaryDeep: '#3b1d8f',
  accent: '#b07cff',
} as const;
