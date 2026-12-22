import { useEffect, useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Col, DatePicker, Descriptions, Drawer, Empty, Form, Input, InputNumber, Modal, Progress, Row, Segmented, Select, Space, Steps, Table, Tag, Tooltip, Typography } from 'antd';
import { CheckOutlined, CloseCircleOutlined, DeleteOutlined, EditOutlined, FileDoneOutlined, PlusOutlined, PrinterOutlined, SendOutlined, StopOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { D } from '@cold/shared-core';
import { api, auth, can, type List, ApiError } from '../../api/client';
import { useActiveSkus, useOwners, usePartners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { esc, printHtml } from '../../lib/printHtml';
import { t, locale } from '../../i18n';

interface SO {
  so_no: string; status: string; order_date: string; delivery_date: string | null; delivery_address: string | null; remark: string | null; close_reason: string | null;
  owner_id: number; owner_name: string; customer_id: number; customer_name: string; created_by: string; approved_by: string | null; created_at: string;
  line_count: number; order_qty: number; allocated_qty: number; shipped_qty: number; est_amount: string; shipped_amount: string; overdue: boolean; credit_overridden: boolean;
}
interface SOLine { id: number; line_no: number; sku_id: number; sku_code: string; sku_name: string; std_unit_weight_kg: string; order_qty: number; unit_price: string;
  allocated_qty: number; shipped_qty: number; shipped_weight_kg: string; shipped_amount: string; open_qty: number; available_qty: number }
interface Shipment { order_no: string; status: string; vehicle_plate: string | null; created_at: string; planned_qty: number; shipped_qty: number; shipped_kg: string; amount: string }
type Wrapped<T> = { items?: T[] } | T[] | undefined;

const SO_STATUS: Record<string, { label: string; color: string; badge: 'default' | 'processing' | 'success' | 'warning' | 'error' }> = {
  DRAFT: { label: t('草稿'), color: 'default', badge: 'default' }, APPROVED: { label: t('已审批'), color: 'blue', badge: 'processing' },
  PARTIAL: { label: t('部分发货'), color: 'orange', badge: 'warning' }, SHIPPED: { label: t('已发齐'), color: 'green', badge: 'success' },
  CLOSED: { label: t('已关闭'), color: 'default', badge: 'default' }, CANCELLED: { label: t('已作废'), color: 'default', badge: 'error' },
};
const OB_STATUS: Record<string, { label: string; color: string }> = { ALLOCATED: { label: t('已配货待发'), color: 'blue' }, SHIPPED: { label: t('已出库'), color: 'green' }, CANCELLED: { label: t('已取消'), color: 'default' } };
const money = (v: string | number) => `¥${Number(v).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
const asArr = <T,>(x: Wrapped<T>): T[] => (Array.isArray(x) ? x : x?.items ?? []);

type EditLine = { key: number; sku_id?: number; order_qty?: number; unit_price?: string };
let lineKey = 1;

function SOEditor({ so, onClose }: { so: Partial<SO> & { lines?: SOLine[] }; onClose: (saved?: string) => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const owners = useOwners().data?.filter((o) => o.is_self_operated);
  const ownerId: number | undefined = Form.useWatch('owner_id', form);
  useEffect(() => { if (!form.getFieldValue('owner_id') && (so.owner_id ?? owners?.[0]?.id)) form.setFieldValue('owner_id', so.owner_id ?? owners?.[0]?.id); }, [owners, so.owner_id, form]);
  const skus = useActiveSkus(ownerId).data;
  const customers = usePartners('CUSTOMER').data?.filter((p) => p.status === 1 && p.partner_type !== 'SUPPLIER');
  // 可用库存（在库 − 已锁定），录单时提示是否缺货；不预占
  const stock = useQuery({ queryKey: ['balances', ownerId], enabled: !!ownerId, queryFn: () => api.get<List<{ sku_code: string; qty: number; locked_qty: number; inv_status: string }>>(`/api/v1/inventory/balances?owner_id=${ownerId}`),
    select: (d) => d.items.filter((b) => b.inv_status === 'AVAILABLE').reduce<Record<string, number>>((m, b) => ({ ...m, [b.sku_code]: (m[b.sku_code] ?? 0) + b.qty - b.locked_qty }), {}) });
  const availOf = (skuId?: number) => { const c = skus?.find((x) => x.id === skuId)?.sku_code; return c ? stock.data?.[c] ?? 0 : 0; };
  const [lines, setLines] = useState<EditLine[]>(() => (so.lines?.length ? so.lines.map((l) => ({ key: lineKey++, sku_id: l.sku_id, order_qty: l.order_qty, unit_price: l.unit_price })) : [{ key: lineKey++ }]));
  const set = (k: number, patch: Partial<EditLine>) => setLines((ls) => ls.map((l) => (l.key === k ? { ...l, ...patch } : l)));
  const est = (l: EditLine) => { const s = skus?.find((x) => x.id === l.sku_id); return s && l.order_qty ? D(s.std_unit_weight_kg).times(l.order_qty) : D(0); };
  const total = lines.reduce((a, l) => a.plus(est(l).times(l.unit_price || 0)), D(0));
  const save = useMutation({
    mutationFn: (b: object) => api.post<{ so_no: string }>('/api/v1/sales/orders', b),
    onSuccess: (r) => { message.success(so.so_no ? t('销售单已保存') : t('已创建销售单 {0}（草稿，待审批）', [r.so_no])); onClose(r.so_no); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    const ok = lines.filter((l) => l.sku_id || l.order_qty || l.unit_price);
    if (!ok.length) return void message.error(t('请至少填写一行商品'));
    const bad = ok.findIndex((l) => !l.sku_id || !l.order_qty || !D(l.unit_price || 0).greaterThan(0));
    if (bad >= 0) return void message.error(t('第 {0} 行：商品、件数、单价都要填写', [bad + 1]));
    if (new Set(ok.map((l) => l.sku_id)).size !== ok.length) return void message.error(t('同一商品请合并为一行'));
    save.mutate({ so_no: so.so_no ?? '', owner_id: ownerId, customer_id: v.customer_id, delivery_date: v.delivery_date?.format('YYYY-MM-DD') ?? '',
      delivery_address: v.delivery_address ?? '', remark: v.remark ?? '', lines: ok.map((l) => ({ sku_id: l.sku_id, order_qty: l.order_qty, unit_price: String(l.unit_price) })) });
  };
  return (
    <Modal title={so.so_no ? t('编辑销售单 {0}', [so.so_no]) : t('新建销售单')} open onCancel={() => onClose()} onOk={submit} confirmLoading={save.isPending} width={940} okText={t('保存草稿')} destroyOnClose>
      <Form form={form} layout="vertical" initialValues={{ customer_id: so.customer_id, delivery_date: so.delivery_date ? dayjs(so.delivery_date) : dayjs().add(1, 'day'), delivery_address: so.delivery_address, remark: so.remark }}>
        <Row gutter={12}>
          <Col span={5}><Form.Item name="owner_id" label={t('销售主体（自营）')} rules={[{ required: true }]}>
            <Select options={owners?.map((o) => ({ value: o.id, label: o.owner_name }))} onChange={() => setLines([{ key: lineKey++ }])} /></Form.Item></Col>
          <Col span={7}><Form.Item name="customer_id" label={t('客户')} rules={[{ required: true, message: t('请选择客户') }]}>
            <Select showSearch optionFilterProp="label" placeholder={t('选择客户')} options={customers?.map((p) => ({ value: p.id, label: `${p.partner_code} ${p.partner_name}` }))}
              notFoundContent={t('没有可用客户，请先在「基础资料 → 供应商与客户」新增')} /></Form.Item></Col>
          <Col span={4}><Form.Item name="delivery_date" label={t('交货日期')}><DatePicker style={{ width: '100%' }} /></Form.Item></Col>
          <Col span={8}><Form.Item name="delivery_address" label={t('送货地址')}><Input /></Form.Item></Col>
          <Col span={24}><Form.Item name="remark" label={t('备注')}><Input /></Form.Item></Col>
        </Row>
      </Form>
      <Table<EditLine> size="small" rowKey="key" pagination={false} dataSource={lines} columns={[
        { title: '#', width: 36, render: (_, __, i) => i + 1 },
        { title: t('商品'), render: (_, l) => <Select showSearch optionFilterProp="label" style={{ width: '100%' }} value={l.sku_id} placeholder={t('编码 / 名称')}
          options={skus?.map((s) => ({ value: s.id, label: `${s.sku_code} ${s.sku_name}` }))} onChange={(v) => set(l.key, { sku_id: v })} /> },
        { title: t('可用库存'), width: 96, align: 'right', render: (_, l) => { if (!l.sku_id) return '-'; const a = availOf(l.sku_id);
          return <span className="mono" style={{ color: l.order_qty && l.order_qty > a ? '#dc2626' : '#64748b' }}>{a} {t('件')}</span>; } },
        { title: t('件数'), width: 110, render: (_, l) => <InputNumber min={1} precision={0} style={{ width: '100%' }} value={l.order_qty} onChange={(v) => set(l.key, { order_qty: v ?? undefined })} /> },
        { title: t('单价 元/kg'), width: 120, render: (_, l) => <InputNumber<string> min="0" stringMode style={{ width: '100%' }} value={l.unit_price} onChange={(v) => set(l.key, { unit_price: v ?? undefined })} /> },
        { title: <Tooltip title={t('件数 × 标准件重，按出库实重结算')}>{t('预估金额')}</Tooltip>, width: 120, align: 'right', render: (_, l) => <span className="mono">{money(est(l).times(l.unit_price || 0).toFixed(2))}</span> },
        { title: '', width: 40, render: (_, l) => <Button size="small" type="text" danger icon={<DeleteOutlined />} disabled={lines.length === 1} onClick={() => setLines((ls) => ls.filter((x) => x.key !== l.key))} /> },
      ]} footer={() => (
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Button size="small" icon={<PlusOutlined />} onClick={() => setLines((ls) => [...ls, { key: lineKey++ }])}>{t('添加商品')}</Button>
          <span>{t('预估合计')} <b className="mono" style={{ fontSize: 16 }}>{money(total.toFixed(2))}</b></span>
        </Space>)} />
      <Typography.Text type="secondary" style={{ fontSize: 14 }}>{t('按件下单、按出库过磅实重结算；录单不占库存，审批后在「出库过磅」按单配货（FEFO 锁定），可分多车发。可用库存为红色表示当前不够，需分批或等到货。')}</Typography.Text>
    </Modal>
  );
}

export function SalesPage() {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const [tab, setTab] = useState('OPEN');
  const statusQ = tab === 'OPEN' ? 'DRAFT,APPROVED,PARTIAL' : tab === 'DONE' ? 'SHIPPED,CLOSED,CANCELLED' : '';
  const [customerId, setCustomerId] = useState<number>();
  const list = useQuery({ queryKey: ['sos', statusQ, customerId], queryFn: () => api.get<List<SO>>(`/api/v1/sales/orders?status=${statusQ}&customer_id=${customerId ?? 0}`), select: (d) => d.items });
  const all = useQuery({ queryKey: ['sos', 'kpi'], queryFn: () => api.get<List<SO>>('/api/v1/sales/orders?status=DRAFT,APPROVED,PARTIAL'), select: (d) => d.items });
  const month = useQuery({ queryKey: ['sos', 'month'], queryFn: () => api.get<List<SO>>('/api/v1/sales/orders'), select: (d) => d.items.filter((o) => dayjs(o.order_date).isSame(dayjs(), 'month')) });
  const customers = usePartners('CUSTOMER').data;
  const [sel, setSel] = useState<string | null>(null);
  const so = [...(list.data ?? []), ...(all.data ?? [])].find((p) => p.so_no === sel);
  const detail = useQuery({ queryKey: ['so', sel], enabled: !!sel, queryFn: () => api.get<{ lines: Wrapped<SOLine>; shipments: Wrapped<Shipment> }>(`/api/v1/sales/orders/${sel}`) });
  const lines = asArr(detail.data?.lines), shipments = asArr(detail.data?.shipments);
  const [editing, setEditing] = useState<(Partial<SO> & { lines?: SOLine[] }) | null>(null);
  const [closing, setClosing] = useState<SO | null>(null);
  const [cform] = Form.useForm();
  const me = auth.user()?.name;
  const canEdit = can('sales.edit'), canApprove = can('sales.approve');

  const act = useMutation({
    mutationFn: (b: { so_no: string; action: string; reason?: string; override_credit?: boolean }) => api.post('/api/v1/sales/orders/action', b),
    onSuccess: (_, b) => {
      message.success(b.override_credit ? t('已超额度强制放行（已记录放行人）') : { approve: t('已审批，可在出库过磅按单配货'), cancel: t('已作废'), close: t('已关闭') }[b.action]);
      setClosing(null); qc.invalidateQueries({ queryKey: ['sos'] }); qc.invalidateQueries({ queryKey: ['so'] }); qc.invalidateQueries({ queryKey: ['so-credit'] });
    },
    onError: (e: Error, b) => {
      // 超信用额度：给出明细，由超级管理员确认后强制放行（服务端校验身份并记录放行人）
      if (b.action === 'approve' && !b.override_credit && (e as ApiError).code === 'CREDIT_LIMIT') {
        modal.confirm({ title: t('超出客户信用额度'), okText: t('强制放行'), okButtonProps: { danger: true }, width: 520,
          content: <><Alert type="error" showIcon style={{ margin: '8px 0' }} message={e.message} />
            <Typography.Text type="secondary">{t('建议先催收逾期货款或让客户预付。只有超级管理员可以强制放行，放行人会记录在销售单上。')}</Typography.Text></>,
          onOk: () => act.mutateAsync({ ...b, override_credit: true }) });
        return;
      }
      message.error(e.message);
    },
  });
  const credit = useQuery({ queryKey: ['so-credit', so?.customer_id], enabled: !!so && so.status === 'DRAFT' && (canApprove || canEdit),
    queryFn: () => api.get<{ credit_limit: string; ar_open: string; overdue: string; prepaid: string; open_orders: string; used: string; available: string }>(`/api/v1/partner/credit?customer_id=${so!.customer_id}`) });
  const kpi = useMemo(() => {
    const xs = all.data ?? [];
    const open = xs.filter((o) => o.status !== 'DRAFT');
    return { pending: xs.filter((o) => o.status === 'DRAFT').length, open: open.length, overdue: open.filter((o) => o.overdue).length,
      monthAmt: (month.data ?? []).reduce((a, o) => a.plus(o.shipped_amount), D(0)) };
  }, [all.data, month.data]);

  const print = () => {
    if (!so) return;
    printHtml(t('销售单 {0}', [so.so_no]), `<h2>${t('销售订单')}</h2>
      <div class="meta"><span>${t('单号：')}${esc(so.so_no)}</span><span>${t('客户：')}${esc(so.customer_name)}</span><span>${t('下单：')}${esc(so.order_date)}</span><span>${t('交货：')}${esc(so.delivery_date ?? '-')}</span></div>
      <div class="meta"><span>${t('送货地址：')}${esc(so.delivery_address ?? '-')}</span></div>
      <table><thead><tr><th>#</th><th>${t('商品')}</th><th>${t('订购件数')}</th><th>${t('单价 元/kg')}</th><th>${t('已发件数')}</th><th>${t('已发实重 kg')}</th><th>${t('已发金额')}</th></tr></thead><tbody>
      ${lines.map((l) => `<tr><td>${l.line_no}</td><td>${esc(l.sku_code)} ${esc(l.sku_name)}</td><td class="r">${l.order_qty}</td><td class="r">${esc(l.unit_price)}</td><td class="r">${l.shipped_qty}</td><td class="r">${esc(l.shipped_weight_kg)}</td><td class="r">${esc(l.shipped_amount)}</td></tr>`).join('')}
      </tbody><tfoot><tr><td colspan="6">${t('已发货合计（按出库实重结算）')}</td><td class="r">${esc(so.shipped_amount)}</td></tr></tfoot></table>
      <div class="meta"><span>${t('业务：')}${esc(so.created_by)}</span><span>${t('审批：')}${esc(so.approved_by ?? t('未审批'))}</span></div>`);
  };

  const step = so ? { DRAFT: 0, APPROVED: 1, PARTIAL: 2, SHIPPED: 3, CLOSED: 3, CANCELLED: 0 }[so.status] ?? 0 : 0;
  return (
    <div className="page">
      <PageHead title={t('销售订单')} sub={t('自营出货：业务下单 → 审批 → 出库过磅按单配货（客户、售价以订单为准，件数不超订，可分车）→ 发齐自动完结；客户不要剩余可关闭')}
        extra={canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing({})}>{t('新建销售单')}</Button>} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<EditOutlined />} color="#64748b" label={t('待审批')} value={kpi.pending} unit={t('张')} /></Col>
        <Col span={6}><Kpi icon={<SendOutlined />} color="#1062d6" label={t('待发货订单')} value={kpi.open} unit={t('张')} /></Col>
        <Col span={6}><Kpi icon={<FileDoneOutlined />} color="#16a34a" label={t('本月已发货金额')} value={money(kpi.monthAmt.toFixed(0))} foot={t('按本月下单的订单统计')} /></Col>
        <Col span={6}><Kpi icon={<CloseCircleOutlined />} color={kpi.overdue ? '#dc2626' : '#64748b'} label={t('逾期未发')} value={kpi.overdue} unit={t('张')} foot={t('已过交货日仍未发齐')} /></Col>
      </Row>
      <Card size="small" title={<Segmented value={tab} onChange={(v) => setTab(v as string)} options={[{ label: t('进行中'), value: 'OPEN' }, { label: t('已完结'), value: 'DONE' }, { label: t('全部'), value: 'ALL' }]} />}
        extra={<Select allowClear placeholder={t('按客户')} style={{ width: 220 }} value={customerId} onChange={setCustomerId} options={customers?.map((p) => ({ value: p.id, label: p.partner_name }))} />}>
        <Table<SO> size="small" rowKey="so_no" loading={list.isLoading} dataSource={list.data} pagination={{ pageSize: 15, showSizeChanger: false }}
          onRow={(r) => ({ onClick: () => setSel(r.so_no), style: { cursor: 'pointer' } })} rowClassName={(r) => (r.so_no === sel ? 'ant-table-row-selected' : '')}
          locale={{ emptyText: <Empty description={tab === 'OPEN' ? t('没有进行中的销售单') : t('暂无销售单')} /> }}
          columns={[
            { title: t('销售单号'), dataIndex: 'so_no', render: (v) => <span className="mono">{v}</span> },
            { title: t('客户'), dataIndex: 'customer_name' },
            { title: t('状态'), dataIndex: 'status', render: (v, r) => <Space size={4}><Badge status={SO_STATUS[v]?.badge} text={SO_STATUS[v]?.label} />
              {r.allocated_qty > 0 && <Tag color="blue" bordered={false}>{t('配货中')} {r.allocated_qty}</Tag>}{r.overdue && <Tag color="red" bordered={false}>{t('逾期')}</Tag>}{r.credit_overridden && <Tooltip title={t('超信用额度，超级管理员强制放行')}><Tag color="volcano" bordered={false}>{t('超额放行')}</Tag></Tooltip>}</Space> },
            { title: t('下单 / 交货'), render: (_, r) => <span className="mono" style={{ fontSize: 14 }}>{r.order_date} → {r.delivery_date ?? '-'}</span> },
            { title: t('发货进度'), width: 180, render: (_, r) => <Tooltip title={t('已发 {0} / {1} 件{2}', [r.shipped_qty, r.order_qty, r.allocated_qty ? t('，配货中 {0}', [r.allocated_qty]) : ''])}>
              <Progress size="small" style={{ margin: 0 }} percent={Math.round(((r.shipped_qty + r.allocated_qty) / Math.max(1, r.order_qty)) * 100)}
                success={{ percent: Math.round((r.shipped_qty / Math.max(1, r.order_qty)) * 100) }} status={r.status === 'CLOSED' ? 'exception' : 'normal'} /></Tooltip> },
            { title: t('预估金额'), dataIndex: 'est_amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
            { title: t('已发货金额'), dataIndex: 'shipped_amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> },
            { title: t('业务员'), dataIndex: 'created_by' },
          ]} />
      </Card>
      <Drawer width={860} open={!!sel} onClose={() => setSel(null)} mask={false} title={so && <Space>{t('销售单')} <span className="mono">{so.so_no}</span><Tag color={SO_STATUS[so.status]?.color}>{SO_STATUS[so.status]?.label}</Tag></Space>}
        extra={so && <Space>
          <Button icon={<PrinterOutlined />} onClick={print}>{t('打印')}</Button>
          {so.status === 'DRAFT' && canEdit && <Button icon={<EditOutlined />} onClick={() => setEditing({ ...so, lines })}>{t('编辑')}</Button>}
          {so.status === 'DRAFT' && canApprove && <Tooltip title={so.created_by === me ? t('不能审批自己下的单（超级管理员除外）') : ''}>
            <Button type="primary" icon={<CheckOutlined />} loading={act.isPending} onClick={() => act.mutate({ so_no: so.so_no, action: 'approve' })}>{t('审批通过')}</Button></Tooltip>}
          {(so.status === 'DRAFT' || (so.status === 'APPROVED' && so.shipped_qty === 0 && so.allocated_qty === 0)) && (canEdit || canApprove) &&
            <Button danger icon={<StopOutlined />} onClick={() => modal.confirm({ title: t('作废销售单 {0}？', [so.so_no]), okButtonProps: { danger: true }, onOk: () => act.mutateAsync({ so_no: so.so_no, action: 'cancel' }) })}>{t('作废')}</Button>}
          {(so.status === 'APPROVED' || so.status === 'PARTIAL') && canApprove && <Tooltip title={so.allocated_qty ? t('还有已配货未发的出库单，请先在出库过磅取消') : ''}>
            <Button icon={<CloseCircleOutlined />} disabled={so.allocated_qty > 0} onClick={() => { cform.resetFields(); setClosing(so); }}>{t('关闭')}</Button></Tooltip>}
        </Space>}>
        {so && <>
          <Steps size="small" current={step} status={so.status === 'CANCELLED' || so.status === 'CLOSED' ? 'error' : undefined} style={{ marginBottom: 16 }} items={[
            { title: t('草稿'), description: so.created_by }, { title: t('已审批'), description: so.approved_by ?? '' },
            { title: t('发货中'), description: t('{0}/{1} 件', [so.shipped_qty, so.order_qty]) }, { title: so.status === 'CLOSED' ? t('已关闭') : so.status === 'CANCELLED' ? t('已作废') : t('已发齐') }]} />
          {so.close_reason && <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={`${SO_STATUS[so.status]?.label}${t('：')}${so.close_reason}`} />}
          {so.credit_overridden && <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={t('该单审批时超出客户信用额度，由超级管理员强制放行')} />}
          {so.status === 'DRAFT' && credit.data && (() => {
            const c = credit.data; const limit = Number(c.credit_limit); const after = Number(c.used) + Number(so.est_amount);
            const od = Number(c.overdue) > 0;
            if (!limit && !od) return null;
            return <Alert type={limit && after > limit ? 'error' : od ? 'warning' : 'info'} showIcon style={{ marginBottom: 12 }}
              message={limit ? t('信用额度 {0}：已占用 {1}，本单预估 {2}，审批后 {3}{4}', [money(limit), money(c.used), money(so.est_amount), money(after), after > limit ? t('，超出 {0}', [money(after - limit)]) : t('，剩余 {0}', [money(limit - after)])]) : t('该客户不控制信用额度')}
              description={<span>{t('未收应收')} {money(c.ar_open)}{od && <b style={{ color: '#dc2626' }}>{t('（其中逾期')} {money(c.overdue)}{t('）')}</b>} {t('− 预收')} {money(c.prepaid)} {t('+ 在途订单')} {money(c.open_orders)}</span>} />;
          })()}
          <Descriptions size="small" column={3} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item label={t('客户')}>{so.customer_name}</Descriptions.Item><Descriptions.Item label={t('交货日期')}>{so.delivery_date ?? '-'}{so.overdue && <Tag color="red" bordered={false} style={{ marginLeft: 6 }}>{t('逾期')}</Tag>}</Descriptions.Item>
            <Descriptions.Item label={t('已发货金额')}><b>{money(so.shipped_amount)}</b></Descriptions.Item>
            <Descriptions.Item label={t('送货地址')} span={2}>{so.delivery_address ?? '-'}</Descriptions.Item><Descriptions.Item label={t('备注')}>{so.remark ?? '-'}</Descriptions.Item>
          </Descriptions>
          <Table<SOLine> size="small" rowKey="id" pagination={false} loading={detail.isLoading} dataSource={lines} columns={[
            { title: '#', dataIndex: 'line_no', width: 36 }, { title: t('商品'), render: (_, l) => `${l.sku_code} ${l.sku_name}` },
            { title: t('订购'), dataIndex: 'order_qty', align: 'right', render: (v) => t('{0} 件', [v]) }, { title: t('单价'), dataIndex: 'unit_price', align: 'right', render: (v) => `¥${Number(v)}/kg` },
            { title: t('已发'), align: 'right', render: (_, l) => <span style={{ color: l.shipped_qty >= l.order_qty ? '#16a34a' : undefined }}>{l.shipped_qty} {t('件 ·')} {Number(l.shipped_weight_kg).toFixed(1)} kg</span> },
            { title: t('配货中'), dataIndex: 'allocated_qty', align: 'right', render: (v) => (v ? <Tag color="blue" bordered={false}>{v} {t('件')}</Tag> : '—') },
            { title: t('待发'), dataIndex: 'open_qty', align: 'right', render: (v, l) => (v > 0 ? <Space size={4}><b style={{ color: '#d97706' }}>{v} {t('件')}</b>
              {['APPROVED', 'PARTIAL'].includes(so.status) && l.available_qty < v && <Tooltip title={t('可用库存 {0} 件', [l.available_qty])}><Tag color="red" bordered={false}>{t('缺货')}</Tag></Tooltip>}</Space> : '—') },
            { title: t('已发金额'), dataIndex: 'shipped_amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
          ]} />
          <Typography.Title level={5} style={{ marginTop: 16 }}>{t('出库记录')}</Typography.Title>
          <Table<Shipment> size="small" rowKey="order_no" pagination={false} dataSource={shipments} locale={{ emptyText: t('尚未配货出库') }} columns={[
            { title: t('出库单'), dataIndex: 'order_no', render: (v) => <span className="mono">{v}</span> }, { title: t('时间'), dataIndex: 'created_at', render: (v) => dayjs(v).format('MM-DD HH:mm') },
            { title: t('状态'), dataIndex: 'status', render: (v) => <Tag color={OB_STATUS[v]?.color}>{OB_STATUS[v]?.label ?? v}</Tag> }, { title: t('车牌'), dataIndex: 'vehicle_plate' },
            { title: t('配货 / 实发'), align: 'right', render: (_, r) => t('{0} / {1} 件', [r.planned_qty, r.status === 'SHIPPED' ? r.shipped_qty : '-']) },
            { title: t('实重 kg'), dataIndex: 'shipped_kg', align: 'right', render: (v, r) => (r.status === 'SHIPPED' ? <span className="mono">{Number(v).toFixed(1)}</span> : '-') },
            { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v, r) => (r.status === 'SHIPPED' ? <b className="mono">{money(v)}</b> : '-') },
          ]} />
        </>}
      </Drawer>
      {editing && <SOEditor so={editing} onClose={(no) => { setEditing(null); if (no) { qc.invalidateQueries({ queryKey: ['sos'] }); qc.invalidateQueries({ queryKey: ['so'] }); setSel(no); } }} />}
      <Modal title={t('关闭销售单 {0}', [closing?.so_no ?? ''])} open={!!closing} onCancel={() => setClosing(null)} confirmLoading={act.isPending} okText={t('确认关闭')}
        onOk={async () => { const v = await cform.validateFields().catch(() => null); if (!v) return; act.mutate({ so_no: closing!.so_no, action: 'close', reason: v.reason }); }}>
        <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={t('已发 {0}/{1} 件；关闭后剩余不再发货，已发部分照常结算。', [closing?.shipped_qty, closing?.order_qty])} />
        <Form form={cform} layout="vertical"><Form.Item name="reason" label={t('关闭原因')} rules={[{ required: true, message: t('请填写原因') }]}><Input.TextArea rows={2} placeholder={t('如：客户不再要剩余货物')} /></Form.Item></Form>
      </Modal>
    </div>
  );
}
