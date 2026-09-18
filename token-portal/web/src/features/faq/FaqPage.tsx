import { Spin } from 'antd';
import { useState } from 'react';
import { BRAND } from '../../lib/brand';

const DEFAULT_FAQ_URL = 'https://website.lingmiaoai.com/projects/portal/faq/faq.html';

/**
 * 常见问题页面组件。
 * 挂载 OSS 原型或配置的常见问题页面，高度自适应填满内容区域。
 */
export default function FaqPage() {
  const [loading, setLoading] = useState(true);
  const faqUrl = BRAND.faqUrl || DEFAULT_FAQ_URL;

  return (
    <div
      style={{
        position: 'relative',
        width: '100%',
        height: 'calc(100vh - 56px)',
        minHeight: '70vh',
        background: '#fff',
      }}
    >
      {loading && (
        <div
          style={{
            position: 'absolute',
            inset: 0,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            background: '#fafbfc',
            zIndex: 10,
          }}
        >
          <Spin size="large" tip="加载常见问题..." />
        </div>
      )}
      <iframe
        src={faqUrl}
        title="常见问题"
        style={{
          border: 0,
          width: '100%',
          height: '100%',
          display: 'block',
        }}
        sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-downloads"
        referrerPolicy="no-referrer"
        onLoad={() => setLoading(false)}
      />
    </div>
  );
}
