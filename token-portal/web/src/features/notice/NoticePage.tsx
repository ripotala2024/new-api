import { Spin } from 'antd';
import { useState } from 'react';

const NOTICE_URL = 'https://website.lingmiaoai.com/projects/portal/notice/outputs/system-announcement-demo.html';

export default function NoticePage() {
  const [loading, setLoading] = useState(true);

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
          <Spin size="large" tip="加载站点公告..." />
        </div>
      )}
      <iframe
        src={NOTICE_URL}
        title="站点公告"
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
