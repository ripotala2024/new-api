import { Button, Input, message } from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { login } from '../lib/api';
import { useSession } from '../lib/session-context';

export default function Login() {
  const [password, setPassword] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const { refresh } = useSession();
  const navigate = useNavigate();

  const submit = async () => {
    if (!password) return;
    setSubmitting(true);
    try {
      await login(password);
      await refresh();
      message.success('已进入管理员模式');
      navigate('/');
    } catch (e) {
      message.error(e instanceof Error ? e.message : '登录失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="login-wrap">
      <div className="login-card">
        <h1 className="login-title">管理员登录</h1>
        <p className="login-sub">
          登录后可见 11 维评分明细、Token 用量审计、完整失败原因，并可手工发起检测。
          <br />
          未登录也能查看各档位的判定与趋势。
        </p>
        <Input.Password
          placeholder="管理密码"
          value={password}
          autoFocus
          onChange={(e) => setPassword(e.target.value)}
          onPressEnter={() => void submit()}
        />
        <Button
          type="primary"
          block
          style={{ marginTop: 14 }}
          loading={submitting}
          onClick={() => void submit()}
        >
          登录
        </Button>
        <Button type="link" block style={{ marginTop: 6 }} onClick={() => navigate('/')}>
          返回看板
        </Button>
      </div>
    </div>
  );
}
