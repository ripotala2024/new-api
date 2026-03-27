import { useState } from 'react'
import { Card, Form, Button, Toast } from '@douyinfe/semi-ui'
import { useAuth } from '../hooks/useAuth'
import { useNavigate } from 'react-router-dom'

export default function Login() {
  const { login } = useAuth()
  const navigate = useNavigate()
  const [loading, setLoading] = useState(false)

  const handleSubmit = async (values: { password: string }) => {
    setLoading(true)
    try {
      await login(values.password)
      Toast.success('登录成功')
      navigate('/')
    } catch {
      Toast.error('密码错误')
    } finally {
      setLoading(false)
    }
  }

  return (
    <div style={{ display: 'flex', justifyContent: 'center', alignItems: 'center', height: '100vh', background: '#f0f2f5' }}>
      <Card title="New API 控制面板" style={{ width: 400 }}>
        <Form onSubmit={handleSubmit}>
          <Form.Input
            field="password"
            label="管理员密码"
            type="password"
            rules={[{ required: true, message: '请输入密码' }]}
          />
          <Button type="primary" htmlType="submit" loading={loading} block>
            登录
          </Button>
        </Form>
      </Card>
    </div>
  )
}
