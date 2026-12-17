import { useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Checkbox, Col, Empty, Form, Input, Modal, Row, Select, Space, Switch, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { CopyOutlined, CrownOutlined, DeleteOutlined, EditOutlined, LockOutlined, PlusOutlined, SafetyOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { api, auth, can, type List } from '../../api/client';
import { useSave } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import './users.css';

type User = { id: number; username: string; display_name: string; role: string; status: number; created_at: string };
type Perm = { code: string; group: string; label: string; desc?: string };
type Role = { code: string; name: string; description: string | null; is_builtin: boolean; is_admin: boolean; user_count: number; active_users: number; perms: string[]; updated_at: string };

const ROLE_COLOR: Record<string, string> = { BOSS: 'gold', FINANCE: 'purple', DOCK_CLERK: 'blue', KEEPER: 'cyan' };
const roleColor = (code: string) => ROLE_COLOR[code] ?? 'geekblue';

const usePerms = () => useQuery({ queryKey: ['permissions'], queryFn: () => api.get<List<Perm>>('/api/v1/sys/permissions'), select: (d) => d.items, staleTime: Infinity });
const useRoles = () => useQuery({ queryKey: ['roles'], queryFn: () => api.get<List<Role>>('/api/v1/sys/roles'), select: (d) => d.items });

// ---------------- 用户 ----------------
function UsersTab() {
  const { data, isLoading } = useQuery({ queryKey: ['users'], queryFn: () => api.get<List<User>>('/api/v1/sys/users'), select: (d) => d.items });
  const roles = useRoles();
  const roleOf = (c: string) => roles.data?.find((r) => r.code === c);
  const [editing, setEditing] = useState<Partial<User> | null>(null);
  const [kw, setKw] = useState('');
  const [roleF, setRoleF] = useState<string>();
  const [form] = Form.useForm();
  const save = useSave<object>('/api/v1/sys/users', ['users', 'roles']);
  const meName = auth.user()?.name;
  const rows = useMemo(() => (data ?? []).filter((u) => (!roleF || u.role === roleF) && (!kw || `${u.username}${u.display_name}`.includes(kw))), [data, kw, roleF]);
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: editing?.id ?? 0, password: v.password ?? '', status: v.enabled ? 1 : 2 });
      setEditing(null);
    } catch { /* 错误已由 useSave 提示 */ }
  };
  const picked = roleOf(Form.useWatch('role', form) ?? '');
  return (
    <>
      <Space style={{ marginBottom: 10 }} wrap>
        <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); setEditing({}); }}>新增用户</Button>
        <Input.Search allowClear placeholder="账号 / 姓名" style={{ width: 200 }} onChange={(e) => setKw(e.target.value)} />
        <Select allowClear placeholder="按角色筛选" style={{ width: 160 }} value={roleF} onChange={setRoleF} options={(roles.data ?? []).map((r) => ({ value: r.code, label: r.name }))} />
      </Space>
      <Table<User> rowKey="id" size="small" loading={isLoading} dataSource={rows} pagination={false} columns={[
        { title: '账号', dataIndex: 'username', render: (v) => <span className="mono">{v}</span> },
        { title: '姓名', dataIndex: 'display_name', render: (v) => <Space size={4}>{v}{v === meName && <Tag bordered={false}>我</Tag>}</Space> },
        { title: '角色', dataIndex: 'role', render: (v) => <Tag color={roleColor(v)} icon={roleOf(v)?.is_admin ? <CrownOutlined /> : undefined}>{roleOf(v)?.name ?? v}</Tag> },
        { title: '权限数', dataIndex: 'role', render: (v) => { const r = roleOf(v); return r ? (r.is_admin ? '全部' : `${r.perms.length} 项`) : '-'; } },
        { title: '状态', dataIndex: 'status', render: (v) => (v === 1 ? <Badge status="success" text="启用" /> : <Badge status="default" text="停用" />) },
        { title: '创建时间', dataIndex: 'created_at', render: (v) => dayjs(v).format('YYYY-MM-DD') },
        { title: '', width: 60, render: (_, u) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...u, password: '', enabled: u.status === 1 }); setEditing(u); }} /> },
      ]} />
      <Modal title={editing?.id ? '编辑用户' : '新增用户'} open={!!editing} onCancel={() => setEditing(null)} onOk={submit} confirmLoading={save.isPending} destroyOnClose width={560}>
        <Form form={form} layout="vertical" initialValues={{ role: 'DOCK_CLERK', enabled: true }}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="username" label="账号" rules={[{ required: true }, { pattern: /^[a-zA-Z0-9_.-]{3,32}$/, message: '3~32 位字母数字' }]}><Input autoComplete="off" /></Form.Item></Col>
            <Col span={12}><Form.Item name="display_name" label="姓名" rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={12}><Form.Item name="role" label="角色" rules={[{ required: true }]}>
              <Select options={(roles.data ?? []).map((r) => ({ value: r.code, label: <Space size={4}>{r.is_admin && <CrownOutlined style={{ color: '#d4a017' }} />}{r.name}</Space> }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="enabled" label="启用" valuePropName="checked" extra="停用后 10 秒内强制下线"><Switch /></Form.Item></Col>
            {picked && <Col span={24}><Alert type={picked.is_admin ? 'warning' : 'info'} showIcon style={{ marginBottom: 12 }}
              message={picked.is_admin ? '超级管理员拥有全部权限，请谨慎分配' : `「${picked.name}」共 ${picked.perms.length} 项权限`}
              description={picked.description} /></Col>}
            <Col span={24}><Form.Item name="password" label={editing?.id ? '重置密码（留空不修改）' : '初始密码'} rules={[{ required: !editing?.id, message: '请设置密码' }, { min: 8, message: '至少 8 位' }]}>
              <Input.Password autoComplete="new-password" /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- 角色与权限 ----------------
function RolesTab() {
  const { modal } = App.useApp();
  const perms = usePerms();
  const roles = useRoles();
  const canEdit = can('sys.role');
  const myRole = auth.user()?.role;
  const myPerms = auth.perms();
  const iAmAdmin = roles.data?.find((r) => r.code === myRole)?.is_admin ?? false;
  const [sel, setSel] = useState<string>();
  const role = roles.data?.find((r) => r.code === (sel ?? roles.data?.[0]?.code));
  const [draft, setDraft] = useState<string[] | null>(null);
  const [creating, setCreating] = useState<{ from?: Role } | null>(null);
  const [form] = Form.useForm();
  const save = useSave<object>('/api/v1/sys/roles', ['roles', 'me'], '角色权限已保存，在线用户 1 分钟内生效');
  const del = useSave<object>('/api/v1/sys/roles/delete', ['roles'], '角色已删除');

  const groups = useMemo(() => {
    const m = new Map<string, Perm[]>();
    (perms.data ?? []).forEach((p) => m.set(p.group, [...(m.get(p.group) ?? []), p]));
    return [...m.entries()];
  }, [perms.data]);
  const current = draft ?? role?.perms ?? [];
  const locked = !canEdit || !role || role.is_admin || role.code === myRole;
  const lockReason = !canEdit ? '你没有「角色与权限」维护权限' : role?.is_admin ? '超级管理员拥有全部权限，不可修改' : role?.code === myRole ? '不能修改自己所在角色的权限' : '';
  const grantable = (code: string) => iAmAdmin || myPerms.includes(code); // 防越权：只能授予自己有的权限
  const dirty = draft !== null && role && (draft.length !== role.perms.length || draft.some((p) => !role.perms.includes(p)));
  const pick = (code: string) => {
    if (dirty) {
      modal.confirm({ title: '放弃未保存的修改？', onOk: () => { setDraft(null); setSel(code); } });
    } else { setDraft(null); setSel(code); }
  };
  const toggle = (codes: string[], on: boolean) => {
    const set = new Set(current);
    codes.filter(grantable).forEach((c) => (on ? set.add(c) : set.delete(c)));
    setDraft((perms.data ?? []).map((p) => p.code).filter((c) => set.has(c)));
  };
  const submitNew = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, is_new: true, perms: (creating?.from?.perms ?? []).filter(grantable) });
      setCreating(null); setDraft(null); setSel(String(v.code).toUpperCase());
    } catch { /* 错误已由 useSave 提示 */ }
  };

  return (
    <Row gutter={14}>
      <Col xs={24} lg={7}>
        <div className="role-list">
          {(roles.data ?? []).map((r) => (
            <div key={r.code} className={`role-item ${r.code === role?.code ? 'active' : ''}`} onClick={() => pick(r.code)}>
              <div className="role-item-head">
                <Space size={6}>{r.is_admin ? <CrownOutlined style={{ color: '#d4a017' }} /> : <SafetyOutlined style={{ color: '#64748b' }} />}<b>{r.name}</b>
                  <span className="mono" style={{ fontSize: 11, color: '#94a3b8' }}>{r.code}</span></Space>
                <Space size={4}>{r.is_builtin && <Tag bordered={false}>内置</Tag>}{r.code === myRole && <Tag bordered={false} color="blue">我的角色</Tag>}</Space>
              </div>
              <div className="role-item-desc">{r.description || '—'}</div>
              <div className="role-item-meta"><span>{r.is_admin ? '全部权限' : `${r.perms.length} / ${perms.data?.length ?? 0} 项权限`}</span><span>{r.active_users} 人启用{r.user_count > r.active_users ? ` · ${r.user_count - r.active_users} 停用` : ''}</span></div>
            </div>))}
          {canEdit && <Button block type="dashed" icon={<PlusOutlined />} onClick={() => { form.resetFields(); setCreating({}); }}>新建角色</Button>}
        </div>
      </Col>
      <Col xs={24} lg={17}>
        {!role ? <Empty /> : (
          <Card size="small" className="perm-card"
            title={<Space>{role.name}<span style={{ fontWeight: 400, color: '#94a3b8', fontSize: 12 }}>{role.is_admin ? '全部权限' : `已选 ${current.length} 项`}</span>
              {dirty && <Tag color="orange">未保存</Tag>}</Space>}
            extra={<Space>
              {canEdit && <Tooltip title="以此角色的权限为模板新建"><Button size="small" icon={<CopyOutlined />} onClick={() => { form.resetFields(); form.setFieldsValue({ name: `${role.name}（副本）` }); setCreating({ from: role }); }}>复制为新角色</Button></Tooltip>}
              {canEdit && !role.is_builtin && <Button size="small" danger icon={<DeleteOutlined />} disabled={role.user_count > 0}
                onClick={() => modal.confirm({ title: `删除角色「${role.name}」？`, okButtonProps: { danger: true }, onOk: () => del.mutateAsync({ code: role.code }).then(() => setSel(undefined)) })}>删除</Button>}
              {!locked && <Button size="small" disabled={!dirty} onClick={() => setDraft(null)}>撤销</Button>}
              {!locked && <Button size="small" type="primary" disabled={!dirty} loading={save.isPending}
                onClick={() => save.mutate({ code: role.code, name: role.name, description: role.description ?? '', perms: current }, { onSuccess: () => setDraft(null) })}>保存权限</Button>}
            </Space>}>
            {lockReason && <Alert type="info" showIcon icon={<LockOutlined />} message={lockReason} style={{ marginBottom: 12 }} />}
            <div className="perm-groups">
              {groups.map(([g, ps]) => {
                const codes = ps.map((p) => p.code);
                const on = codes.filter((c) => role.is_admin || current.includes(c)).length;
                return (
                  <div key={g} className="perm-group">
                    <div className="perm-group-head">
                      <Checkbox disabled={locked} checked={on === codes.length} indeterminate={on > 0 && on < codes.length} onChange={(e) => toggle(codes, e.target.checked)}><b>{g}</b></Checkbox>
                      <span className="perm-count">{on}/{codes.length}</span>
                    </div>
                    <div className="perm-items">
                      {ps.map((p) => {
                        const checked = role.is_admin || current.includes(p.code);
                        const noGrant = !grantable(p.code);
                        return (
                          <Tooltip key={p.code} title={noGrant && !locked ? '你自己没有此权限，不能授予' : p.desc}>
                            <label className={`perm-item ${checked ? 'on' : ''} ${locked || noGrant ? 'disabled' : ''}`}>
                              <Checkbox checked={checked} disabled={locked || noGrant} onChange={(e) => toggle([p.code], e.target.checked)} />
                              <div><div>{p.label}{p.code === 'profit.view' && <Tag color="red" bordered={false} style={{ marginLeft: 6 }}>敏感</Tag>}</div>
                                <div className="mono perm-code">{p.code}</div></div>
                            </label>
                          </Tooltip>);
                      })}
                    </div>
                  </div>);
              })}
            </div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              权限同时控制菜单、按钮与后端接口；保存后在线用户 1 分钟内自动生效，无需重新登录。基础资料的查看（下拉选项）对所有登录用户开放。
            </Typography.Text>
          </Card>)}
      </Col>
      <Modal title={creating?.from ? `复制「${creating.from.name}」为新角色` : '新建角色'} open={!!creating} onCancel={() => setCreating(null)} onOk={submitNew} confirmLoading={save.isPending} destroyOnClose>
        <Form form={form} layout="vertical">
          <Form.Item name="code" label="角色编码" rules={[{ required: true }, { pattern: /^[A-Za-z][A-Za-z0-9_]{1,23}$/, message: '2~24 位字母、数字、下划线，字母开头' }]} extra="保存后自动转为大写，不可修改">
            <Input placeholder="QC_INSPECTOR" /></Form.Item>
          <Form.Item name="name" label="角色名称" rules={[{ required: true }]}><Input placeholder="质检员" /></Form.Item>
          <Form.Item name="description" label="职责说明"><Input.TextArea rows={2} placeholder="如：到车验温、超温收货授权" /></Form.Item>
          {creating?.from && <Alert type="info" showIcon message={`将带入 ${creating.from.perms.filter(grantable).length} 项权限，创建后可继续调整`} />}
        </Form>
      </Modal>
    </Row>
  );
}

export function UsersPage() {
  const tabs = [
    ...(can('sys.user') ? [{ key: 'users', label: '用户', children: <UsersTab /> }] : []),
    ...(can('sys.role', 'sys.user') ? [{ key: 'roles', label: '角色与权限', children: <RolesTab /> }] : []),
  ];
  return (
    <div className="page">
      <PageHead title="用户与权限" sub="按岗位建角色、给角色勾选权限，再把角色分配给用户；停用或调整角色 10 秒内生效" />
      <Card size="small"><Tabs items={tabs} /></Card>
    </div>
  );
}
