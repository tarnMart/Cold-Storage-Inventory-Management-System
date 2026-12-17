import { useState } from 'react';
import { Button, Card, Col, Form, Input, Modal, Row, Select, Switch, Table, Tag } from 'antd';
import { EditOutlined, PlusOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { api, type List } from '../../api/client';
import { useSave } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';

type User = { id: number; username: string; display_name: string; role: string; status: number; created_at: string };
export const ROLES: Record<string, { label: string; color: string; desc: string }> = {
  BOSS: { label: '老板', color: 'gold', desc: '全部功能 + 基础资料与账号维护' },
  FINANCE: { label: '财务', color: 'purple', desc: '驾驶舱、对账单、计费合同、风控报表' },
  DOCK_CLERK: { label: '磅房文员', color: 'blue', desc: '月台入库 / 出库 / 期初赋码 / 库内作业' },
  KEEPER: { label: '库管员', color: 'cyan', desc: '库存台账、移库、盘点' },
};

export function UsersPage() {
  const { data, isLoading } = useQuery({ queryKey: ['users'], queryFn: () => api.get<List<User>>('/api/v1/sys/users'), select: (d) => d.items });
  const [editing, setEditing] = useState<Partial<User> | null>(null);
  const [form] = Form.useForm();
  const save = useSave<object>('/api/v1/sys/users', ['users']);
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: editing?.id ?? 0, password: v.password ?? '', status: v.enabled ? 1 : 2 });
      setEditing(null);
    } catch { /* 错误已由 useSave 提示 */ }
  };
  return (
    <div className="page">
      <PageHead title="用户与角色" sub="按岗位分配角色；停用后立即无法登录（已登录会话在令牌到期后失效）" extra={
        <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); setEditing({}); }}>新增用户</Button>} />
      <Card size="small">
        <Table<User> rowKey="id" size="small" loading={isLoading} dataSource={data} pagination={false} columns={[
          { title: '账号', dataIndex: 'username', render: (v) => <span className="mono">{v}</span> }, { title: '姓名', dataIndex: 'display_name' },
          { title: '角色', dataIndex: 'role', render: (v) => <Tag color={ROLES[v]?.color}>{ROLES[v]?.label ?? v}</Tag> },
          { title: '权限范围', dataIndex: 'role', render: (v) => <span style={{ color: '#64748b' }}>{ROLES[v]?.desc}</span> },
          { title: '状态', dataIndex: 'status', render: (v) => (v === 1 ? <Tag color="green">启用</Tag> : <Tag>停用</Tag>) },
          { title: '创建时间', dataIndex: 'created_at', render: (v) => dayjs(v).format('YYYY-MM-DD') },
          { title: '', width: 60, render: (_, u) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...u, password: '', enabled: u.status === 1 }); setEditing(u); }} /> },
        ]} />
      </Card>
      <Modal title={editing?.id ? '编辑用户' : '新增用户'} open={!!editing} onCancel={() => setEditing(null)} onOk={submit} confirmLoading={save.isPending} destroyOnClose>
        <Form form={form} layout="vertical" initialValues={{ role: 'DOCK_CLERK', enabled: true }}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="username" label="账号" rules={[{ required: true }, { pattern: /^[a-zA-Z0-9_.-]{3,32}$/, message: '3~32 位字母数字' }]}><Input autoComplete="off" /></Form.Item></Col>
            <Col span={12}><Form.Item name="display_name" label="姓名" rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={12}><Form.Item name="role" label="角色" rules={[{ required: true }]}><Select options={Object.entries(ROLES).map(([value, r]) => ({ value, label: r.label }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="enabled" label="启用" valuePropName="checked"><Switch /></Form.Item></Col>
            <Col span={24}><Form.Item name="password" label={editing?.id ? '重置密码（留空不修改）' : '初始密码'} rules={[{ required: !editing?.id, message: '请设置密码' }, { min: 8, message: '至少 8 位' }]}>
              <Input.Password autoComplete="new-password" /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </div>
  );
}
