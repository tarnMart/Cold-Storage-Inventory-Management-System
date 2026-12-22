import { useState } from 'react';
import { Alert, Button, Form, Input, Typography } from 'antd';
import { DashboardOutlined, LockOutlined, SafetyCertificateOutlined, ThunderboltOutlined, UserOutlined } from '@ant-design/icons';
import { useNavigate } from 'react-router-dom';
import { api, auth } from '../api/client';
import { homePath } from './access';
import { t } from '../i18n';
import { LangSwitch } from '../i18n/LangSwitch';

export function Login() {
  const nav = useNavigate();
  const [err, setErr] = useState('');
  const [loading, setLoading] = useState(false);
  const onFinish = async (v: { username: string; password: string }) => {
    setLoading(true); setErr('');
    try {
      const r = await api.post<{ token: string; role: string; display_name: string; role_name: string; permissions: string[] }>('/api/v1/auth/login', v);
      auth.set(r.token, r.display_name, r.role);
      auth.setMe(r);
      nav(homePath());
    } catch (e) {
      setErr((e as Error).message);
    } finally { setLoading(false); }
  };
  return (
    <div className="login-wrap">
      <div className="login-brand">
        <div style={{ fontSize: 16, fontWeight: 600 }}>{t('❄ 冷链智控 WMS')}</div>
        <div>
          <h1>{t('冷库进销存与智能分析')}</h1>
          <div style={{ opacity: 0.8, marginBottom: 28 }}>{t('自营商贸 · 第三方代管 · 混合经营 一体化管理底座')}</div>
          <div className="login-feature"><ThunderboltOutlined /><div><b>{t('月台极速作业')}</b><div style={{ opacity: 0.75 }}>{t('浏览器直连地磅、扫码枪、条码机，全键盘抄码过磅')}</div></div></div>
          <div className="login-feature"><SafetyCertificateOutlined /><div><b>{t('件重双控 · 账实相符')}</b><div style={{ opacity: 0.75 }}>{t('FEFO 锁库、尾箱干耗自动平账、人工改磅全程留痕')}</div></div></div>
          <div className="login-feature"><DashboardOutlined /><div><b>{t('成本穿透 · 算清净利')}</b><div style={{ opacity: 0.75 }}>{t('库租、电费、装卸费穿透到每一个批次')}</div></div></div>
        </div>
        <div style={{ opacity: 0.5, fontSize: 14 }}>{t('© 冷链智控')}</div>
      </div>
      <div style={{ display: 'grid', placeItems: 'center', background: '#fff', position: 'relative' }}>
        <div style={{ position: 'absolute', top: 20, right: 24 }}><LangSwitch color="#475569" /></div>
        <div style={{ width: 340 }}>
          <Typography.Title level={3} style={{ marginBottom: 4 }}>{t('欢迎登录')}</Typography.Title>
          <Typography.Text type="secondary">{t('请使用园区分配的账号')}</Typography.Text>
          {err && <Alert type="error" showIcon message={err} style={{ marginTop: 16 }} />}
          <Form onFinish={onFinish} layout="vertical" size="large" style={{ marginTop: 24 }}>
            <Form.Item name="username" rules={[{ required: true, message: t('请输入账号') }]}><Input prefix={<UserOutlined />} placeholder={t('账号')} autoFocus /></Form.Item>
            <Form.Item name="password" rules={[{ required: true, message: t('请输入密码') }]}><Input.Password prefix={<LockOutlined />} placeholder={t('密码')} /></Form.Item>
            <Button type="primary" htmlType="submit" block loading={loading}>{t('登 录')}</Button>
          </Form>
          <Typography.Paragraph type="secondary" style={{ fontSize: 14, marginTop: 16 }}>{t('演示账号：boss / dock1，密码 admin123')}</Typography.Paragraph>
        </div>
      </div>
    </div>
  );
}
