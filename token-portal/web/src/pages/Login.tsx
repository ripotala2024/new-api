import {
  AppstoreOutlined,
  KeyOutlined,
  LockOutlined,
  SafetyCertificateOutlined,
} from '@ant-design/icons';
import { Alert, Button, Form, Grid, Input, Typography } from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import Logo from '../components/Logo';
import { login } from '../lib/api';
import { BRAND, BRAND_COLORS } from '../lib/brand';
import type { Session } from '../lib/types';

const { Title, Text } = Typography;

interface Props {
  onSuccess: (s: Session) => void;
  /** 由会话失效跳回时展示的提示 */
  initialError?: string;
}

/** 门户叙事：查询 + 服务入口 + 安全 */
const FEATURES = [
  { icon: <KeyOutlined />, title: '令牌查询', desc: '额度、统计与调用明细' },
  { icon: <AppstoreOutlined />, title: '服务入口', desc: '内置与扩展服务一站到达' },
  { icon: <SafetyCertificateOutlined />, title: '安全无痕', desc: '令牌不落盘，关闭页面即清空' },
];

export default function Login({ onSuccess, initialError = '' }: Props) {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(initialError);
  const navigate = useNavigate();
  const screens = Grid.useBreakpoint();
  // lg 以下隐藏品牌展示区，避免窄屏下表单被挤到折叠
  const showBrandPanel = screens.lg === true;

  async function handleSubmit({ token }: { token: string }) {
    setLoading(true);
    setError('');
    try {
      const trimmed = token.trim();
      const result = await login(trimmed);
      const session: Session = {
        token: trimmed,
        station: result.station,
        stationName: result.station_name,
        tokenName: result.token_name,
      };
      // sessionStorage 由 SessionProvider.loginSuccess 统一写入
      onSuccess(session);
      navigate('/app/notice', { replace: true });
    } catch (err) {
      setError(err instanceof Error ? err.message : '查询失败');
    } finally {
      setLoading(false);
    }
  }

  return (
    <div style={{ minHeight: '100vh', display: 'flex', background: '#fff' }}>
      {showBrandPanel && (
        <section
          style={{
            flex: '1 1 54%',
            position: 'relative',
            overflow: 'hidden',
            display: 'flex',
            flexDirection: 'column',
            justifyContent: 'center',
            padding: '64px 7vw',
            background: `linear-gradient(150deg, ${BRAND_COLORS.primaryDeep} 0%, ${BRAND_COLORS.primary} 62%, #8b5cf6 100%)`,
            color: '#fff',
          }}
        >
          {/* 装饰光斑：纯视觉，不承载信息 */}
          <div
            aria-hidden
            style={{
              position: 'absolute',
              top: -140,
              right: -100,
              width: 460,
              height: 460,
              borderRadius: '50%',
              background: 'radial-gradient(circle, rgba(255,255,255,.16), transparent 70%)',
            }}
          />
          <div
            aria-hidden
            style={{
              position: 'absolute',
              bottom: -180,
              left: -80,
              width: 420,
              height: 420,
              borderRadius: '50%',
              background: `radial-gradient(circle, ${BRAND_COLORS.accent}40, transparent 70%)`,
            }}
          />

          <div style={{ position: 'relative', maxWidth: 520 }}>
            <div style={{ display: 'flex', alignItems: 'center', gap: 16, marginBottom: 48 }}>
              <Logo size={46} inverse />
              <span style={{ fontSize: 22, fontWeight: 600, letterSpacing: '.5px' }}>
                {BRAND.company}
              </span>
            </div>

            <h1
              style={{
                margin: '0 0 20px',
                fontSize: 40,
                lineHeight: 1.25,
                fontWeight: 600,
                letterSpacing: '-.5px',
                whiteSpace: 'pre-line',
              }}
            >
              {BRAND.heroTitle}
            </h1>
            <p
              style={{
                margin: '0 0 52px',
                fontSize: 17,
                lineHeight: 1.7,
                color: 'rgba(255,255,255,.85)',
                maxWidth: 420,
              }}
            >
              {BRAND.heroSubtitle}
            </p>

            <div style={{ display: 'flex', flexDirection: 'column', gap: 26 }}>
              {FEATURES.map((f) => (
                <div key={f.title} style={{ display: 'flex', alignItems: 'center', gap: 18 }}>
                  <span
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      justifyContent: 'center',
                      flex: '0 0 46px',
                      height: 46,
                      borderRadius: 12,
                      background: 'rgba(255,255,255,.15)',
                      border: '1px solid rgba(255,255,255,.16)',
                      fontSize: 20,
                    }}
                  >
                    {f.icon}
                  </span>
                  <div>
                    <div style={{ fontSize: 16, fontWeight: 600, marginBottom: 3 }}>{f.title}</div>
                    <div style={{ color: 'rgba(255,255,255,.72)', fontSize: 14 }}>{f.desc}</div>
                  </div>
                </div>
              ))}
            </div>
          </div>

          <Text
            style={{
              position: 'absolute',
              bottom: 40,
              left: '7vw',
              color: 'rgba(255,255,255,.55)',
              fontSize: 13,
            }}
          >
            © {new Date().getFullYear()} {BRAND.copyright}
          </Text>
        </section>
      )}

      <section
        style={{
          flex: showBrandPanel ? '1 1 46%' : '1 1 100%',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          padding: '48px 24px',
        }}
      >
        <div style={{ width: '100%', maxWidth: 400 }}>
          {!showBrandPanel && (
            <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 40 }}>
              <Logo size={38} />
              <span style={{ fontSize: 17, fontWeight: 600 }}>{BRAND.company}</span>
            </div>
          )}

          <Title level={2} style={{ marginBottom: 8, fontWeight: 600 }}>
            {BRAND.product}
          </Title>
          <Text type="secondary" style={{ display: 'block', fontSize: 15, marginBottom: 36 }}>
            {BRAND.tagline}
          </Text>

          {error && (
            <Alert
              type="error"
              message={error}
              showIcon
              closable
              onClose={() => setError('')}
              style={{ marginBottom: 24 }}
            />
          )}

          <Form
            layout="vertical"
            onFinish={handleSubmit}
            requiredMark={false}
            disabled={loading}
            size="large"
          >
            <Form.Item
              name="token"
              label="API 令牌"
              rules={[{ required: true, message: '请填写令牌' }]}
              extra="需填写完整令牌，仅输入前几位无法查询"
            >
              <Input.Password
                prefix={<KeyOutlined style={{ color: '#bfbfbf' }} />}
                placeholder="sk-…"
                autoFocus
                autoComplete="off"
                allowClear
              />
            </Form.Item>

            <Form.Item style={{ marginTop: 32, marginBottom: 20 }}>
              <Button type="primary" htmlType="submit" block loading={loading}>
                进入服务中心
              </Button>
            </Form.Item>
          </Form>

          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 7,
              color: '#8c8c8c',
              fontSize: 13,
            }}
          >
            <LockOutlined />
            <span>令牌仅作登录凭据，不落盘、不进服务端日志</span>
          </div>
        </div>
      </section>
    </div>
  );
}
