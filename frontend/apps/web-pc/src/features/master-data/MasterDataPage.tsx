import { useMemo, useState } from 'react';
import {
  Alert, App, Button, Card, Checkbox, Col, Form, Input, InputNumber, Modal, Row, Select, Space, Switch, Table, Tabs, Tag, Tooltip, Typography,
} from 'antd';
import { AppstoreAddOutlined, EditOutlined, LockOutlined, PlusOutlined, SearchOutlined, UnlockOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { TEMP_ZONES } from '@cold/shared-core';
import { api, can, type List } from '../../api/client';
import { useLocations, useOwners, usePartners, useSave, useSkus } from '../../api/hooks';
import type { Location, Owner, Partner, Room, Sku } from '../../api/types';
import { PageHead } from '../../components/PageHead';
import { ZONE_COLOR } from '../../theme';
import { t, locale } from '../../i18n';

const zoneTag = (v: string) => <Tag color={ZONE_COLOR[v]}>{t(TEMP_ZONES[v as keyof typeof TEMP_ZONES] ?? v)}</Tag>;
const ZONE_OPTS = Object.entries(TEMP_ZONES).map(([value, label]) => ({ value, label: t(label) }));
const BILLING: Record<string, string> = { DAILY_WEIGHT: t('按日按吨'), FIXED_PALLET: t('包托（元/托·月）'), FIXED_AREA: t('包面积（元/月）') };
const CATEGORY = ['FROZEN_MEAT', 'SEAFOOD', 'POULTRY', 'PRODUCE', 'DAIRY', 'OTHER'].map((v) => ({ value: v, label: v }));
const statusTag = (s: number) => (s === 2 ? <Tag>{t('停用')}</Tag> : <Tag color="green">{t('启用')}</Tag>);
// 表单数值统一以字符串提交，后端用 decimal 解析
const str = (v: unknown) => (v === undefined || v === null || v === '' ? '0' : String(v));

function useEditor<T>() {
  const [editing, setEditing] = useState<Partial<T> | null>(null);
  return { editing, open: (v: Partial<T> = {}) => setEditing(v), close: () => setEditing(null) };
}

// ---------------- 冷间 ----------------
function RoomsTab({ canEdit }: { canEdit: boolean }) {
  const { data, isLoading } = useQuery({ queryKey: ['rooms'], queryFn: () => api.get<List<Room>>('/api/v1/master/rooms'), select: (d) => d.items });
  const ed = useEditor<Room>();
  const [form] = Form.useForm();
  const save = useSave<object>('/api/v1/master/rooms', ['rooms', 'overview', 'locations']);
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: ed.editing?.id ?? 0, min_temp_c: str(v.min_temp_c), max_temp_c: str(v.max_temp_c), volume_m3: str(v.volume_m3), cost_weight_factor: str(v.cost_weight_factor), alarm_tolerance_c: str(v.alarm_tolerance_c), status: v.enabled ? 1 : 2 });
      ed.close();
    } catch { /* 错误已由 useSave 提示 */ }
  };
  return (
    <>
      <Space style={{ marginBottom: 10 }}>{canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); ed.open({}); }}>{t('新增冷间')}</Button>}</Space>
      <Table<Room> size="small" rowKey="id" loading={isLoading} dataSource={data} pagination={false} columns={[
        { title: t('编码'), dataIndex: 'room_code', render: (v) => <span className="mono">{v}</span> }, { title: t('名称'), dataIndex: 'room_name' },
        { title: t('温区'), dataIndex: 'temp_zone', render: zoneTag }, { title: t('设定温度'), render: (_, r) => `${r.min_temp_c} ~ ${r.max_temp_c} ℃` },
        { title: t('容积 m³'), dataIndex: 'volume_m3', align: 'right' }, { title: t('托位上限'), dataIndex: 'max_pallets', align: 'right' },
        { title: <Tooltip title={t('电费一级分摊权重：-25℃≈1.5，-18℃≈1.2，0~4℃≈0.7')}>{t('能耗权重')}</Tooltip>, dataIndex: 'cost_weight_factor', align: 'right' },
        { title: <Tooltip title={t('超出设定区间 + 容差且持续该时长才告警；门持续打开超时告警')}>{t('温控告警')}</Tooltip>, render: (_, r) => <span style={{ fontSize: 13 }}>±{r.alarm_tolerance_c}℃ · {r.alarm_sustain_min} {t('分 · 门')} {r.door_alarm_min} {t('分')}</span> },
        { title: t('状态'), dataIndex: 'status', render: statusTag },
        ...(canEdit ? [{ title: '', width: 60, render: (_: unknown, r: Room) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...r, enabled: r.status !== 2 }); ed.open(r); }} /> }] : []),
      ]} />
      <Modal title={ed.editing?.id ? t('编辑冷间') : t('新增冷间')} open={!!ed.editing} onCancel={ed.close} onOk={submit} confirmLoading={save.isPending} destroyOnClose width={560}>
        <Form form={form} layout="vertical" initialValues={{ temp_zone: 'FROZEN', min_temp_c: -20, max_temp_c: -16, cost_weight_factor: 1.2, max_pallets: 100, enabled: true, alarm_tolerance_c: 1, alarm_sustain_min: 15, door_alarm_min: 10 }}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="room_code" label={t('冷间编码')} rules={[{ required: true }]}><Input placeholder="CR-F02" /></Form.Item></Col>
            <Col span={12}><Form.Item name="room_name" label={t('冷间名称')} rules={[{ required: true }]}><Input placeholder={t('2号冷冻间')} /></Form.Item></Col>
            <Col span={12}><Form.Item name="temp_zone" label={t('温区')} rules={[{ required: true }]} extra={ed.editing?.id ? t('有在库货物时不允许改温区') : undefined}><Select options={ZONE_OPTS} /></Form.Item></Col>
            <Col span={6}><Form.Item name="min_temp_c" label={t('最低℃')} rules={[{ required: true }]}><InputNumber style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={6}><Form.Item name="max_temp_c" label={t('最高℃')} rules={[{ required: true }]}><InputNumber style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="volume_m3" label={t('有效容积 m³')} rules={[{ required: true }]}><InputNumber min={1} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="max_pallets" label={t('托位上限')}><InputNumber min={0} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="cost_weight_factor" label={t('能耗权重')} rules={[{ required: true }]}><InputNumber min={0.1} step={0.1} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="alarm_tolerance_c" label={t('告警容差 ℃')} tooltip={t('超出设定区间多少度开始计时')}><InputNumber min={0} max={10} step={0.5} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="alarm_sustain_min" label={t('持续分钟')} tooltip={t('持续超限达到该时长才告警，过滤开门瞬时温升')}><InputNumber min={1} max={240} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="door_alarm_min" label={t('开门告警分钟')}><InputNumber min={1} max={240} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="enabled" label={t('启用')} valuePropName="checked"><Switch /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- 往来单位 ----------------
const PTYPE: Record<string, { label: string; color: string }> = { SUPPLIER: { label: t('供应商'), color: 'orange' }, CUSTOMER: { label: t('客户'), color: 'green' }, BOTH: { label: t('供应商 + 客户'), color: 'geekblue' } };

function PartnersTab({ canEdit }: { canEdit: boolean }) {
  const { data, isLoading } = usePartners();
  const ed = useEditor<Partner>();
  const [form] = Form.useForm();
  const [type, setType] = useState('');
  const [kw, setKw] = useState('');
  const save = useSave<object>('/api/v1/master/partners', ['partners']);
  const rows = useMemo(() => (data ?? []).filter((p) => (!type || p.partner_type === type || p.partner_type === 'BOTH') && (!kw || `${p.partner_code}${p.partner_name}${p.contact_name ?? ''}`.includes(kw))), [data, type, kw]);
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      const blank = (x: unknown) => (x ?? '') as string;
      await save.mutateAsync({ ...v, id: ed.editing?.id ?? 0, contact_name: blank(v.contact_name), contact_phone: blank(v.contact_phone), address: blank(v.address),
        tax_no: blank(v.tax_no), remark: blank(v.remark), payment_days: v.payment_days ?? 0, credit_limit: String(v.credit_limit ?? 0), status: v.enabled ? 1 : 2 });
      ed.close();
    } catch { /* 错误已由 useSave 提示 */ }
  };
  return (
    <>
      <Space style={{ marginBottom: 10 }} wrap>
        {canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); ed.open({}); }}>{t('新增往来单位')}</Button>}
        <Select value={type} onChange={setType} style={{ width: 130 }} options={[{ value: '', label: t('全部类型') }, { value: 'SUPPLIER', label: t('供应商') }, { value: 'CUSTOMER', label: t('客户') }]} />
        <Input allowClear prefix={<SearchOutlined />} placeholder={t('编码 / 名称 / 联系人')} style={{ width: 220 }} onChange={(e) => setKw(e.target.value)} />
      </Space>
      <Table<Partner> size="small" rowKey="id" loading={isLoading} dataSource={rows} pagination={{ pageSize: 20, showSizeChanger: false }} columns={[
        { title: t('编码'), dataIndex: 'partner_code', render: (v) => <span className="mono">{v}</span> }, { title: t('名称'), dataIndex: 'partner_name' },
        { title: t('类型'), dataIndex: 'partner_type', render: (v) => <Tag color={PTYPE[v]?.color}>{PTYPE[v]?.label}</Tag> },
        { title: t('联系人'), render: (_, p) => <span>{p.contact_name ?? '-'}{p.contact_phone && <span style={{ color: '#94a3b8', marginLeft: 6 }}>{p.contact_phone}</span>}</span> },
        { title: t('账期'), dataIndex: 'payment_days', render: (v) => t('{0} 天', [v]) },
        { title: t('信用额度'), dataIndex: 'credit_limit', align: 'right', render: (v, p) => (p.partner_type === 'SUPPLIER' ? '-' : Number(v) > 0 ? <span className="mono">¥{Number(v).toLocaleString(locale)}</span> : <span style={{ color: '#94a3b8' }}>{t('不控制')}</span>) },
        { title: t('税号'), dataIndex: 'tax_no', render: (v) => <span className="mono" style={{ fontSize: 13 }}>{v ?? '-'}</span> },
        { title: t('采购单'), dataIndex: 'po_count', align: 'right' }, { title: t('状态'), dataIndex: 'status', render: statusTag },
        ...(canEdit ? [{ title: '', width: 60, render: (_: unknown, p: Partner) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...p, enabled: p.status !== 2 }); ed.open(p); }} /> }] : []),
      ]} />
      <Modal title={ed.editing?.id ? t('编辑往来单位') : t('新增往来单位')} open={!!ed.editing} onCancel={ed.close} onOk={submit} confirmLoading={save.isPending} destroyOnClose width={640}>
        <Form form={form} layout="vertical" initialValues={{ partner_type: 'SUPPLIER', payment_days: 30, credit_limit: 0, enabled: true }}>
          <Row gutter={12}>
            <Col span={8}><Form.Item name="partner_code" label={t('单位编码')} rules={[{ required: true }]}><Input placeholder="S005" /></Form.Item></Col>
            <Col span={16}><Form.Item name="partner_name" label={t('单位名称')} rules={[{ required: true }]}><Input placeholder={t('营业执照上的全称')} /></Form.Item></Col>
            <Col span={8}><Form.Item name="partner_type" label={t('类型')} rules={[{ required: true }]}><Select options={Object.entries(PTYPE).map(([value, x]) => ({ value, label: x.label }))} /></Form.Item></Col>
            <Col span={8}><Form.Item name="contact_name" label={t('联系人')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="contact_phone" label={t('电话')}><Input /></Form.Item></Col>
            <Col span={16}><Form.Item name="tax_no" label={t('统一社会信用代码 / 税号')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="payment_days" label={t('账期（天）')} tooltip={t('供应商：我方付款账期；客户：对方回款账期')}><InputNumber min={0} max={365} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item noStyle shouldUpdate={(a, b) => a.partner_type !== b.partner_type}>{({ getFieldValue }) => (
              <Form.Item name="credit_limit" label={t('信用额度（元）')} tooltip={t('客户未收应收 − 预收 + 在途订单 不得超过额度，超出时审批销售单被拦截（超级管理员可强制放行）；0 = 不控制')}
                hidden={getFieldValue('partner_type') === 'SUPPLIER'}><InputNumber min={0} precision={0} step={10000} style={{ width: '100%' }} /></Form.Item>)}</Form.Item></Col>
            <Col span={16}><Form.Item name="address" label={t('地址')}><Input /></Form.Item></Col>
            <Col span={16}><Form.Item name="remark" label={t('备注')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="enabled" label={t('启用')} valuePropName="checked" extra={t('有未完结采购单时不能停用')}><Switch /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- IoT 设备 ----------------
interface Device { id: number; device_code: string; device_name: string; device_type: string; room_id: number | null; room_name: string | null; status: number;
  last_seen_at: string | null; offline_after_min: number; online: boolean | null; created_at: string }

function DevicesTab() {
  const { modal } = App.useApp();
  const { data, isLoading } = useQuery({ queryKey: ['devices'], queryFn: () => api.get<List<Device>>('/api/v1/master/devices'), select: (d) => d.items, refetchInterval: 30_000 });
  const rooms = useQuery({ queryKey: ['rooms'], queryFn: () => api.get<List<Room>>('/api/v1/master/rooms'), select: (d) => d.items.filter((r) => r.temp_zone !== 'STAGING') });
  const [open, setOpen] = useState(false);
  const [form] = Form.useForm();
  const create = useSave<object, { id: number; token: string }>('/api/v1/master/devices', ['devices', 'iot-rooms'], t('设备已登记'));
  const rotate = useSave<object, { id: number; token: string }>('/api/v1/master/devices/rotate-token', ['devices'], t('令牌已重置'));
  // 明文令牌只显示这一次：服务端只存 SHA-256
  const showToken = (code: string, token: string) => modal.success({
    title: t('{0} 设备令牌', [code]), width: 520,
    content: <div><Alert type="warning" showIcon style={{ margin: '8px 0' }} message={t('令牌只显示这一次，请立即配置到采集端（请求头 X-Device-Token）。丢失后只能重置。')} />
      <Typography.Paragraph copyable={{ text: token }} className="mono" style={{ background: '#f8fafc', padding: 8, borderRadius: 6, wordBreak: 'break-all' }}>{token}</Typography.Paragraph></div>,
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      const r = await create.mutateAsync({ ...v, room_id: v.room_id ?? null, offline_after_min: v.offline_after_min ?? 0 });
      setOpen(false);
      showToken(v.device_code, r.token);
    } catch { /* 错误已由 useSave 提示 */ }
  };
  const type = Form.useWatch('device_type', form);
  return (
    <>
      <Space style={{ marginBottom: 10 }}>
        <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); setOpen(true); }}>{t('登记设备')}</Button>
        <span style={{ color: '#94a3b8', fontSize: 13 }}>{t('采集端（iot-collector）用设备令牌调用 POST /api/v1/iot/ingest 上报；温湿度探头 5 分钟、电表 15 分钟一条为宜')}</span>
      </Space>
      <Table<Device> size="small" rowKey="id" loading={isLoading} dataSource={data} pagination={false} columns={[
        { title: t('编码'), dataIndex: 'device_code', render: (v) => <span className="mono">{v}</span> }, { title: t('名称'), dataIndex: 'device_name' },
        { title: t('类型'), dataIndex: 'device_type', render: (v) => (v === 'METER' ? <Tag color="gold">{t('智能电表')}</Tag> : <Tag color="cyan">{t('温湿度门磁')}</Tag>) },
        { title: t('冷间'), dataIndex: 'room_name', render: (v, d) => v ?? (d.device_type === 'METER' ? t('制冷主机总表') : '-') },
        { title: t('状态'), render: (_, d) => (d.status !== 1 ? <Tag>{t('停用')}</Tag> : d.online ? <Tag color="green">{t('在线')}</Tag> : <Tag color="red">{d.last_seen_at ? t('离线') : t('未上报')}</Tag>) },
        { title: t('最新读数'), dataIndex: 'last_seen_at', render: (v) => (v ? new Date(v).toLocaleString(locale, { hour12: false }) : '-') },
        { title: t('离线判定'), dataIndex: 'offline_after_min', render: (v) => t('{0} 分钟', [v]) },
        { title: '', width: 100, render: (_, d) => <Button size="small" type="link" onClick={() => modal.confirm({ title: t('重置 {0} 的令牌？', [d.device_code]), content: t('旧令牌立即失效，采集端需更新配置后才能继续上报。'),
          onOk: async () => { const r = await rotate.mutateAsync({ id: d.id }); showToken(d.device_code, r.token); } })}>{t('重置令牌')}</Button> },
      ]} />
      <Modal title={t('登记 IoT 设备')} open={open} onCancel={() => setOpen(false)} onOk={submit} confirmLoading={create.isPending} destroyOnClose>
        <Form form={form} layout="vertical" initialValues={{ device_type: 'SENSOR' }}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="device_code" label={t('设备编码')} rules={[{ required: true }]}><Input placeholder="TH-F03" /></Form.Item></Col>
            <Col span={12}><Form.Item name="device_name" label={t('设备名称')} rules={[{ required: true }]}><Input placeholder={t('3号冷冻间探头')} /></Form.Item></Col>
            <Col span={12}><Form.Item name="device_type" label={t('类型')} rules={[{ required: true }]}><Select options={[{ value: 'SENSOR', label: t('温湿度门磁探头') }, { value: 'METER', label: t('智能电表') }]} /></Form.Item></Col>
            <Col span={12}><Form.Item name="room_id" label={t('所在冷间')} rules={type === 'SENSOR' ? [{ required: true, message: t('探头必须绑定冷间') }] : []}
              extra={type === 'METER' ? t('不选 = 制冷主机总表（共用表按容积×权重分摊）') : undefined}>
              <Select allowClear options={(rooms.data ?? []).map((r) => ({ value: r.id, label: r.room_name }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="offline_after_min" label={t('离线判定分钟')} tooltip={t('超过该时长无新读数即开离线告警；不填按类型默认（探头 10、电表 35）')}><InputNumber min={2} max={1440} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- 库位 ----------------
function LocationsTab({ canEdit }: { canEdit: boolean }) {
  const { message } = App.useApp();
  const { data, isLoading } = useLocations();
  const rooms = useQuery({ queryKey: ['rooms'], queryFn: () => api.get<List<Room>>('/api/v1/master/rooms'), select: (d) => d.items });
  const [roomId, setRoomId] = useState<number>(0);
  const [kw, setKw] = useState('');
  const ed = useEditor<Location>();
  const [form] = Form.useForm();
  const [genOpen, setGenOpen] = useState(false);
  const [gen] = Form.useForm();
  const [preview, setPreview] = useState<{ count: number; sample: string[] } | null>(null);
  const save = useSave<object>('/api/v1/master/locations', ['locations']);
  const batch = useSave<object, { created: number; skipped: number }>('/api/v1/master/locations/batch', ['locations'], t('库位已生成'));

  const rows = useMemo(() => (data ?? []).filter((l) => (!roomId || l.room_id === roomId) && (!kw || l.loc_code.toLowerCase().includes(kw.toLowerCase()))), [data, roomId, kw]);
  const toggleLock = (l: Location) => save.mutate({ ...l, max_weight_kg: str(l.max_weight_kg), aisle_no: l.aisle_no ?? '', rack_no: l.rack_no ?? '', is_locked: !l.is_locked });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: ed.editing?.id ?? 0, max_weight_kg: str(v.max_weight_kg) });
      ed.close();
    } catch { /* 错误已由 useSave 提示 */ }
  };
  const doPreview = async () => {
    const v = await gen.validateFields().catch(() => null);
    if (!v) return;
    try { setPreview(await api.post('/api/v1/master/locations/batch', { ...v, dry_run: true })); } catch (e) { message.error((e as Error).message); }
  };
  const doGenerate = async () => {
    const v = await gen.validateFields().catch(() => null);
    if (!v) return;
    try {
      const r = await batch.mutateAsync({ ...v, dry_run: false });
      message.info(t('新建 {0} 个，已存在跳过 {1} 个', [r.created, r.skipped]));
      setGenOpen(false); setPreview(null);
    } catch { /* 错误已由 useSave 提示 */ }
  };
  return (
    <>
      <Space style={{ marginBottom: 10 }} wrap>
        <Select style={{ width: 180 }} value={roomId} onChange={setRoomId} options={[{ value: 0, label: t('全部冷间') }, ...(rooms.data ?? []).map((r) => ({ value: r.id, label: r.room_name }))]} />
        <Input allowClear prefix={<SearchOutlined />} placeholder={t('库位码')} style={{ width: 200 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        {canEdit && <Button type="primary" icon={<AppstoreAddOutlined />} onClick={() => { gen.resetFields(); setPreview(null); setGenOpen(true); }}>{t('批量生成库位')}</Button>}
        {canEdit && <Button icon={<PlusOutlined />} onClick={() => { form.resetFields(); ed.open({}); }}>{t('单个新增')}</Button>}
      </Space>
      <Table<Location> size="small" rowKey="id" loading={isLoading} dataSource={rows} pagination={{ pageSize: 20, showTotal: (tx) => t('共 {0} 个库位', [tx]) }} columns={[
        { title: t('库位码'), dataIndex: 'loc_code', render: (v) => <span className="mono">{v}</span> }, { title: t('冷间'), dataIndex: 'room_name' },
        { title: t('温区'), dataIndex: 'temp_zone', render: zoneTag },
        { title: t('类型'), dataIndex: 'loc_type', render: (v) => (v === 'PICK_FACE' ? <Tag color="gold">{t('黄金拆零位')}</Tag> : v === 'STAGING' ? <Tag>{t('月台')}</Tag> : <Tag>{t('存储位')}</Tag>) },
        { title: t('巷道 / 排 / 层'), render: (_, r) => `${r.aisle_no ?? '-'} / ${r.rack_no ?? '-'} / ${r.level_no}` },
        { title: <Tooltip title={t('数值越小越靠近月台，FEFO 同到期日时优先')}>{t('拣货优先级')}</Tooltip>, dataIndex: 'pick_priority', align: 'right' },
        { title: t('承重 kg'), dataIndex: 'max_weight_kg', align: 'right' },
        { title: t('状态'), dataIndex: 'is_locked', render: (v) => (v ? <Tag color="red" icon={<LockOutlined />}>{t('锁定')}</Tag> : <Tag color="green">{t('可用')}</Tag>) },
        ...(canEdit ? [{ title: '', width: 120, render: (_: unknown, l: Location) => (
          <Space size={0}>
            <Tooltip title={l.is_locked ? t('解锁') : t('锁定（盘点/维修，锁定后不可上架/拣货）')}><Button size="small" type="link" icon={l.is_locked ? <UnlockOutlined /> : <LockOutlined />} onClick={() => toggleLock(l)} /></Tooltip>
            <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue(l); ed.open(l); }} />
          </Space>) }] : []),
      ]} />

      <Modal title={t('批量生成库位')} open={genOpen} onCancel={() => setGenOpen(false)} width={560} destroyOnClose
        footer={[<Button key="p" onClick={doPreview}>{t('预览')}</Button>, <Button key="g" type="primary" disabled={!preview} loading={batch.isPending} onClick={doGenerate}>{t('确认生成')} {preview?.count ?? ''} {t('个')}</Button>]}>
        <Form form={gen} layout="vertical" initialValues={{ aisles: 2, racks: 5, levels: 3, pick_face_level1: true }} onValuesChange={() => setPreview(null)}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="room_id" label={t('冷间')} rules={[{ required: true, message: t('请选择冷间') }]}><Select options={(rooms.data ?? []).map((r) => ({ value: r.id, label: `${r.room_code} ${r.room_name}` }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="prefix" label={t('编码前缀')} extra={t('留空则使用冷间编码')}><Input placeholder="F02" /></Form.Item></Col>
            <Col span={8}><Form.Item name="aisles" label={t('巷道数')} rules={[{ required: true }]}><InputNumber min={1} max={50} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="racks" label={t('每巷道排数')} rules={[{ required: true }]}><InputNumber min={1} max={100} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="levels" label={t('每排层数')} rules={[{ required: true }]}><InputNumber min={1} max={10} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={24}><Form.Item name="pick_face_level1" valuePropName="checked"><Checkbox>{t('第 1 层设为黄金拆零位（FEFO 同到期优先拣）')}</Checkbox></Form.Item></Col>
          </Row>
        </Form>
        {preview && <Alert type="success" showIcon message={t('将生成 {0} 个库位', [preview.count])} description={<span className="mono">{preview.sample.slice(0, 3).join(t('、'))} … {preview.sample[preview.sample.length - 1]}</span>} />}
        <Alert style={{ marginTop: 8 }} type="info" message={t('编码规则：前缀-A巷道-R排-L层；已存在的库位码自动跳过，可重复执行补齐。')} />
      </Modal>

      <Modal title={ed.editing?.id ? t('编辑库位') : t('新增库位')} open={!!ed.editing} onCancel={ed.close} onOk={submit} confirmLoading={save.isPending} destroyOnClose>
        <Form form={form} layout="vertical" initialValues={{ loc_type: 'STORAGE', level_no: 1, pick_priority: 100, max_weight_kg: 1500 }}>
          <Row gutter={12}>
            <Col span={12}><Form.Item name="room_id" label={t('冷间')} rules={[{ required: true }]}><Select disabled={!!ed.editing?.id} options={(rooms.data ?? []).map((r) => ({ value: r.id, label: r.room_name }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="loc_code" label={t('库位码')} rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={12}><Form.Item name="loc_type" label={t('类型')}><Select options={[{ value: 'STORAGE', label: t('存储位') }, { value: 'PICK_FACE', label: t('黄金拆零位') }, { value: 'STAGING', label: t('月台暂存') }]} /></Form.Item></Col>
            <Col span={12}><Form.Item name="pick_priority" label={t('拣货优先级')}><InputNumber min={0} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="aisle_no" label={t('巷道')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="rack_no" label={t('排')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="level_no" label={t('层')}><InputNumber min={1} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={12}><Form.Item name="max_weight_kg" label={t('承重 kg')}><InputNumber min={1} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={12}><Form.Item name="is_locked" label={t('锁定')} valuePropName="checked"><Switch /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- 商品 ----------------
function SkusTab({ canEdit }: { canEdit: boolean }) {
  const { data, isLoading } = useSkus(0);
  const { data: owners } = useOwners(true);
  const ownerName = new Map(owners?.map((o) => [o.id, o.owner_name]));
  const [kw, setKw] = useState('');
  const ed = useEditor<Sku>();
  const [form] = Form.useForm();
  const save = useSave<object>('/api/v1/master/skus', ['skus']);
  const rows = (data ?? []).filter((s) => !kw || `${s.sku_code}${s.sku_name}`.toLowerCase().includes(kw.toLowerCase()));
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: ed.editing?.id ?? 0, std_unit_weight_kg: str(v.std_unit_weight_kg), tare_weight_kg: str(v.tare_weight_kg),
        weight_tolerance_pct: str(v.weight_tolerance_pct), std_monthly_shrink_pct: str(v.std_monthly_shrink_pct), status: v.enabled ? 1 : 2 });
      ed.close();
    } catch { /* 错误已由 useSave 提示 */ }
  };
  return (
    <>
      <Space style={{ marginBottom: 10 }}>
        <Input allowClear prefix={<SearchOutlined />} placeholder={t('编码 / 名称')} style={{ width: 220 }} value={kw} onChange={(e) => setKw(e.target.value)} />
        {canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); ed.open({}); }}>{t('新增商品')}</Button>}
      </Space>
      <Table<Sku> size="small" rowKey="id" loading={isLoading} dataSource={rows} pagination={{ pageSize: 20 }} columns={[
        { title: t('编码'), dataIndex: 'sku_code', render: (v) => <span className="mono">{v}</span> }, { title: t('名称'), dataIndex: 'sku_name' },
        { title: t('货主'), dataIndex: 'owner_id', render: (v) => ownerName.get(v) ?? v }, { title: t('品类'), dataIndex: 'category_code' },
        { title: t('温区'), dataIndex: 'req_temp_zone', render: zoneTag }, { title: t('计量'), dataIndex: 'is_catch_weight', render: (v) => (v ? <Tag color="blue">{t('非标抄码')}</Tag> : <Tag>{t('定重')}</Tag>) },
        { title: t('标准件重'), dataIndex: 'std_unit_weight_kg', align: 'right' }, { title: t('单件皮重'), dataIndex: 'tare_weight_kg', align: 'right' },
        { title: t('浮动阈值'), dataIndex: 'weight_tolerance_pct', render: (v) => `±${v}%` }, { title: t('保质期'), dataIndex: 'shelf_life_days', render: (v) => t('{0} 天', [v]) },
        { title: t('状态'), dataIndex: 'status', render: statusTag },
        ...(canEdit ? [{ title: '', width: 60, render: (_: unknown, s: Sku) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...s, enabled: s.status !== 2 }); ed.open(s); }} /> }] : []),
      ]} />
      <Modal title={ed.editing?.id ? t('编辑商品') : t('新增商品')} open={!!ed.editing} onCancel={ed.close} onOk={submit} confirmLoading={save.isPending} destroyOnClose width={680}>
        <Form form={form} layout="vertical" initialValues={{ owner_id: 1, req_temp_zone: 'FROZEN', category_code: 'FROZEN_MEAT', uom_qty: t('件'), is_catch_weight: true, tare_weight_kg: 0, weight_tolerance_pct: 5, std_monthly_shrink_pct: 0.3, warn_days_before_exp: 30, enabled: true }}>
          <Row gutter={12}>
            <Col span={8}><Form.Item name="owner_id" label={t('所属货主')} rules={[{ required: true }]} extra={ed.editing?.id ? t('有库存时不可改') : undefined}><Select options={owners?.map((o) => ({ value: o.id, label: o.owner_name }))} /></Form.Item></Col>
            <Col span={8}><Form.Item name="sku_code" label={t('商品编码')} rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="sku_name" label={t('商品名称')} rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="category_code" label={t('品类')} rules={[{ required: true }]}><Select options={CATEGORY} /></Form.Item></Col>
            <Col span={8}><Form.Item name="req_temp_zone" label={t('存储温区')} rules={[{ required: true }]}><Select options={ZONE_OPTS.filter((z) => z.value !== 'STAGING')} /></Form.Item></Col>
            <Col span={4}><Form.Item name="uom_qty" label={t('件单位')}><Input /></Form.Item></Col>
            <Col span={4}><Form.Item name="is_catch_weight" label={t('非标抄码')} valuePropName="checked"><Switch /></Form.Item></Col>
            <Col span={6}><Form.Item name="std_unit_weight_kg" label={t('标准件重 kg')} rules={[{ required: true }]}><InputNumber min={0.001} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={6}><Form.Item name="tare_weight_kg" label={t('单件皮重 kg')}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={6}><Form.Item name="weight_tolerance_pct" label={t('浮动阈值 %')} rules={[{ required: true }]}><InputNumber min={0.1} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={6}><Form.Item name="std_monthly_shrink_pct" label={t('月标准干耗 %')}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="shelf_life_days" label={t('保质期（天）')} rules={[{ required: true }]}><InputNumber min={1} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="warn_days_before_exp" label={t('临期预警（天）')}><InputNumber min={1} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="enabled" label={t('启用')} valuePropName="checked"><Switch /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

// ---------------- 货主与合同 ----------------
function OwnersTab({ canEdit }: { canEdit: boolean }) {
  const { data, isLoading } = useOwners(true);
  const ed = useEditor<Owner>();
  const [form] = Form.useForm();
  const mode = Form.useWatch('billing_mode', form);
  const self = Form.useWatch('is_self_operated', form);
  const save = useSave<object>('/api/v1/master/owners', ['owners']);
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      await save.mutateAsync({ ...v, id: ed.editing?.id ?? 0, unit_storage_rate: str(v.unit_storage_rate), inbound_handling_rate: str(v.inbound_handling_rate),
      outbound_handling_rate: str(v.outbound_handling_rate), contact_phone: v.contact_phone ?? '', status: v.enabled ? 1 : 2 });
      ed.close();
    } catch { /* 错误已由 useSave 提示 */ }
  };
  const rateLabel = mode === 'FIXED_PALLET' ? t('托位单价 元/托·月') : mode === 'FIXED_AREA' ? t('包面积月租 元/月') : t('冷藏费 元/吨·天');
  return (
    <>
      <Space style={{ marginBottom: 10 }}>{canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => { form.resetFields(); ed.open({}); }}>{t('新增货主')}</Button>}</Space>
      <Table<Owner> size="small" rowKey="id" loading={isLoading} dataSource={data} pagination={false} columns={[
        { title: t('编码'), dataIndex: 'owner_code' }, { title: t('名称'), dataIndex: 'owner_name' },
        { title: t('模式'), dataIndex: 'is_self_operated', render: (v) => (v ? <Tag color="blue">{t('自营')}</Tag> : <Tag color="purple">{t('3PL 代管')}</Tag>) },
        { title: t('计费方式'), dataIndex: 'billing_mode', render: (v) => BILLING[v] ?? v }, { title: t('仓储单价'), dataIndex: 'unit_storage_rate', align: 'right' },
        { title: t('包仓托数'), dataIndex: 'contract_pallets', align: 'right', render: (v, r) => (r.billing_mode === 'FIXED_PALLET' ? v : '-') },
        { title: t('最低起租'), dataIndex: 'min_charge_days', render: (v) => t('{0} 天', [v]) },
        { title: t('装卸 入/出 元/吨'), render: (_, r) => `${r.inbound_handling_rate} / ${r.outbound_handling_rate}` },
        { title: t('电话'), dataIndex: 'contact_phone' }, { title: t('状态'), dataIndex: 'status', render: statusTag },
        ...(canEdit ? [{ title: '', width: 60, render: (_: unknown, o: Owner) => <Button size="small" type="link" icon={<EditOutlined />} onClick={() => { form.setFieldsValue({ ...o, enabled: o.status !== 2 }); ed.open(o); }} /> }] : []),
      ]} />
      <Modal title={ed.editing?.id ? t('编辑货主与计费合同') : t('新增货主')} open={!!ed.editing} onCancel={ed.close} onOk={submit} confirmLoading={save.isPending} destroyOnClose width={640}>
        <Form form={form} layout="vertical" initialValues={{ is_self_operated: false, billing_mode: 'DAILY_WEIGHT', unit_storage_rate: 4, contract_pallets: 0, min_charge_days: 15, inbound_handling_rate: 10, outbound_handling_rate: 10, enabled: true }}>
          <Row gutter={12}>
            <Col span={8}><Form.Item name="owner_code" label={t('货主编码')} rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={10}><Form.Item name="owner_name" label={t('货主名称')} rules={[{ required: true }]}><Input /></Form.Item></Col>
            <Col span={6}><Form.Item name="is_self_operated" label={t('自营')} valuePropName="checked"><Switch disabled={ed.editing?.id === 1} /></Form.Item></Col>
            {!self && <>
              <Col span={12}><Form.Item name="billing_mode" label={t('计费方式')} rules={[{ required: true }]}><Select options={Object.entries(BILLING).map(([value, label]) => ({ value, label }))} /></Form.Item></Col>
              <Col span={12}><Form.Item name="unit_storage_rate" label={rateLabel} rules={[{ required: true }]}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
              {mode === 'FIXED_PALLET' && <Col span={12}><Form.Item name="contract_pallets" label={t('包仓托数')} rules={[{ required: true }]} extra={t('超出部分按托位单价折日计超仓费')}><InputNumber min={1} precision={0} style={{ width: '100%' }} /></Form.Item></Col>}
              {mode === 'DAILY_WEIGHT' && <Col span={12}><Form.Item name="min_charge_days" label={t('最低起租天数')} extra={t('批次出清当月对账单补差')}><InputNumber min={1} precision={0} style={{ width: '100%' }} /></Form.Item></Col>}
            </>}
            {self && <Col span={24}><Alert type="info" showIcon message={t('自营货主仅用于内部仓租核算（日终快照计提），不出具对账单。')} style={{ marginBottom: 12 }} /></Col>}
            <Col span={8}><Form.Item name="inbound_handling_rate" label={t('入库装卸 元/吨')}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="outbound_handling_rate" label={t('出库装卸 元/吨')}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={8}><Form.Item name="contact_phone" label={t('联系电话')}><Input /></Form.Item></Col>
            <Col span={8}><Form.Item name="enabled" label={t('启用')} valuePropName="checked"><Switch /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
    </>
  );
}

export function MasterDataPage() {
  const canWh = can('master.warehouse'), canSku = can('master.sku'), canOwner = can('master.owner'), canDev = can('master.device');
  const anyEdit = canWh || canSku || canOwner || canDev || can('master.partner');
  return (
    <div className="page">
      <PageHead title={t('基础资料')} sub={t('冷间温区、库位拓扑、双单位商品、货主计费合同')} />
      {!anyEdit && <Alert type="info" showIcon message={t('当前角色只读；需要维护请联系管理员分配「基础资料」权限')} />}
      <Card size="small">
        <Tabs items={[
          { key: 'rooms', label: t('冷间'), children: <RoomsTab canEdit={canWh} /> },
          { key: 'locs', label: t('库位'), children: <LocationsTab canEdit={canWh} /> },
          { key: 'skus', label: t('商品'), children: <SkusTab canEdit={canSku} /> },
          { key: 'owners', label: t('货主与合同'), children: <OwnersTab canEdit={canOwner} /> },
          { key: 'partners', label: t('供应商与客户'), children: <PartnersTab canEdit={can('master.partner')} /> },
          ...(canDev ? [{ key: 'devices', label: t('IoT 设备'), children: <DevicesTab /> }] : []),
        ]} />
      </Card>
    </div>
  );
}
