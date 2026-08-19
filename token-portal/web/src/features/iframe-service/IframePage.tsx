import { Button, Result, Spin } from 'antd';
import { useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { fetchServices } from '../../lib/api';
import type { ServiceItem } from '../../lib/types';

/**
 * 扩展服务 iframe 容器。
 * 仅用服务注册表里的 url 作为 src，禁止拼接 token / station / session。
 */
export default function IframePage() {
  const { id } = useParams<{ id: string }>();
  const [loading, setLoading] = useState(true);
  const [item, setItem] = useState<ServiceItem | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setItem(null);
    void fetchServices()
      .then((items) => {
        if (cancelled) return;
        setItem(items.find((s) => s.id === id) ?? null);
      })
      .catch(() => {
        if (!cancelled) setItem(null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  if (loading) {
    return (
      <div style={{ display: 'flex', justifyContent: 'center', padding: 80 }}>
        <Spin size="large" />
      </div>
    );
  }

  if (!item) {
    return (
      <Result
        status="404"
        title="服务不存在"
        subTitle="未找到该扩展服务，可能已被移除或地址无效。"
        extra={
          <Link to="/app/token">
            <Button type="primary">返回令牌查询</Button>
          </Link>
        }
      />
    );
  }

  return (
    <div style={{ height: 'calc(100vh - 56px)', minHeight: '70vh' }}>
      <iframe
        src={item.url}
        title={item.title}
        style={{ border: 0, width: '100%', height: '100%', minHeight: '70vh' }}
        sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
        referrerPolicy="no-referrer"
      />
    </div>
  );
}
