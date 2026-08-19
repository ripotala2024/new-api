import { BRAND } from '../lib/brand';

interface Props {
  size?: number;
  /** 深色底上使用时套一层浅色底衬，避免深紫 logo 融进背景 */
  inverse?: boolean;
}

/** 品牌 logo，源文件在 web/public/logo.png；alt 跟 BRAND.short */
export default function Logo({ size = 40, inverse = false }: Props) {
  const img = (
    <img
      src="/logo.png"
      alt={BRAND.short}
      width={size}
      height={size}
      style={{ display: 'block', objectFit: 'contain' }}
    />
  );

  if (!inverse) return img;

  return (
    <span
      style={{
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center',
        width: size + 16,
        height: size + 16,
        borderRadius: 14,
        background: '#fff',
        boxShadow: '0 4px 16px rgba(0,0,0,.12)',
      }}
    >
      {img}
    </span>
  );
}
