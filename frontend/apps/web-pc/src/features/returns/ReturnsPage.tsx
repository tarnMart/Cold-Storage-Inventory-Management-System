import { useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Col, Descriptions, Drawer, Empty, Form, Input, InputNumber, Modal, Row, Segmented, Select, Space, Steps, Table, Tag, Tooltip, Typography } from 'antd';
import { CheckCircleOutlined, CheckOutlined, CloseCircleOutlined, ExperimentOutlined, ExportOutlined, ImportOutlined, PlusOutlined, PrinterOutlined, RollbackOutlined, StopOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { D } from '@cold/shared-core';
import { api, auth, can, newIdemKey, type List } from '../../api/client';
import { useLocations, usePartners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { esc, printHtml } from '../../lib/printHtml';
import { t, locale } from '../../i18n';

type Dir = 'SALES' | 'PURCHASE';
interface Ret {
  return_no: string; direction: Dir; status: string; ref_order_no: string | null; reason: string; remark: string | null; amount: string | null; partner_id: number; partner_name: string;
  created_by: string; approved_by: string | null; done_by: string | null; created_at: string; done_at: string | null;
  line_count: number; qty: number; weight_kg: string; qc_pending: number; qc_fail: number; sku_names: string;
}
interface RetLine {
  id: number; line_no: number; sku_code: string; sku_name: string; req_temp_zone: string; batch_no: string; exp_date: string; qty: number; unit_price: string;
  locked_weight_kg: string | null; weight_kg: string | null; amount: string | null; lpn_code: string | null; loc_code: string | null;
  qc_result: 'PASS' | 'FAIL' | null; qc_remark: string | null; qc_by: string | null; est_kg: string | null;
}
const STATUS: Record<string, { label: string; badge: 'default' | 'processing' | 'success' | 'warning' | 'error' }> = {
  DRAFT: { label: t('草稿'), badge: 'default' }, APPROVED: { label: t('已审批'), badge: 'processing' }, RECEIVED: { label: t('已收货待检'), badge: 'warning' },
  COMPLETED: { label: t('已完成'), badge: 'success' }, CANCELLED: { label: t('已作废'), badge: 'error' },
};
// 退货原因按中文原值提交（后端校验），只翻译显示
const REASONS = ['质量问题', '包装破损', '温度异常', '错发多发', '临期 / 过期', '客户原因', '其他'];
const T = { SALES: { name: t('销售退货'), who: t('客户'), act: t('过磅收货'), partner: 'CUSTOMER', money: t('冲减应收') }, PURCHASE: { name: t('采购退货'), who: t('供应商'), act: t('过磅出库'), partner: 'SUPPLIER', money: t('冲减应付') } };
const money = (v: string | number | null) => (v == null ? '—' : `¥${Number(v).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`);
const zoneOk = (sku: string, room: string) => sku === room || (sku === 'FROZEN' && room === 'DEEP_FREEZE');

/** 新建销售退货：选原出库单 → 按批次填退货件数（不超过可退） */
function SalesReturnEditor({ onClose }: { onClose: (no?: string) => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const orderNo: string | undefined = Form.useWatch('ref_order_no', form);
  const orders = useQuery({ queryKey: ['ret-src', 'orders'], queryFn: () => api.get<List<{ order_no: string; customer_name: string; so_no: string | null; created_at: string; shipped_qty: number; sku_names: string }>>('/api/v1/returns-src/sales-orders'), select: (d) => d.items });
  const batches = useQuery({ queryKey: ['ret-src', 'batches', orderNo], enabled: !!orderNo,
    queryFn: () => api.get<List<{ batch_id: number; batch_no: string; exp_date: string; sku_code: string; sku_name: string; shipped_qty: number; shipped_kg: string; unit_price: string; returned_qty: number }>>(`/api/v1/returns-src/sales-batches?order_no=${orderNo}`), select: (d) => d.items });
  const [qty, setQty] = useState<Record<number, number | undefined>>({});
  const order = orders.data?.find((o) => o.order_no === orderNo);
  const est = (batches.data ?? []).reduce((a, b) => a.plus(qty[b.batch_id] ? D(b.shipped_kg).div(b.shipped_qty).times(qty[b.batch_id]!).times(b.unit_price) : 0), D(0));
  const save = useMutation({
    mutationFn: (b: object) => api.post<{ return_no: string }>('/api/v1/returns', b),
    onSuccess: (r) => { message.success(t('已创建销售退货 {0}（草稿，待审批）', [r.return_no])); onClose(r.return_no); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    const lines = Object.entries(qty).filter(([, q]) => q && q > 0).map(([id, q]) => ({ batch_id: Number(id), qty: q }));
    if (!lines.length) return void message.error(t('请至少填写一个批次的退货件数'));
    save.mutate({ direction: 'SALES', ref_order_no: v.ref_order_no, reason: v.reason, remark: v.remark ?? '', lines });
  };
  return (
    <Modal title={t('新建销售退货')} open onCancel={() => onClose()} onOk={submit} okText={t('保存草稿')} confirmLoading={save.isPending} width={880} destroyOnClose>
      <Form form={form} layout="vertical" initialValues={{ reason: t('包装破损') }}>
        <Row gutter={12}>
          <Col span={14}><Form.Item name="ref_order_no" label={t('原出库单')} rules={[{ required: true, message: t('请选择原出库单') }]} extra={order && t('{0} · {1} · {2} 出库 {3} 件', [order.customer_name, order.so_no ?? t('现场零售'), dayjs(order.created_at).format('MM-DD HH:mm'), order.shipped_qty])}>
            <Select showSearch optionFilterProp="label" loading={orders.isLoading} placeholder={t('近 90 天已出库的自营单')} onChange={() => setQty({})}
              options={orders.data?.map((o) => ({ value: o.order_no, label: `${o.order_no} · ${o.customer_name} · ${o.sku_names}` }))} /></Form.Item></Col>
          <Col span={5}><Form.Item name="reason" label={t('退货原因')} rules={[{ required: true }]}><Select options={REASONS.map((r) => ({ value: r, label: t(r) }))} /></Form.Item></Col>
          <Col span={5}><Form.Item name="remark" label={t('备注')}><Input /></Form.Item></Col>
        </Row>
      </Form>
      <Table size="small" rowKey="batch_id" pagination={false} loading={batches.isFetching} dataSource={batches.data} locale={{ emptyText: orderNo ? t('该出库单没有可退批次') : t('先选择原出库单') }} columns={[
        { title: t('商品'), render: (_, b) => `${b.sku_code} ${b.sku_name}` }, { title: t('批次 / 到期'), render: (_, b) => <span className="mono" style={{ fontSize: 14 }}>{b.batch_no}<br /><span style={{ color: '#94a3b8' }}>{b.exp_date}</span></span> },
        { title: t('原出库'), align: 'right', render: (_, b) => t('{0} 件 · {1} kg', [b.shipped_qty, Number(b.shipped_kg).toFixed(1)]) }, { title: t('原售价'), dataIndex: 'unit_price', align: 'right', render: (v) => `¥${Number(v)}/kg` },
        { title: t('已退'), dataIndex: 'returned_qty', align: 'right', render: (v) => (v ? t('{0} 件', [v]) : '—') },
        { title: t('本次退货件数'), width: 140, render: (_, b) => { const left = b.shipped_qty - b.returned_qty;
          return <InputNumber min={0} max={left} precision={0} disabled={left <= 0} placeholder={t('最多 {0}', [left])} style={{ width: '100%' }} value={qty[b.batch_id]} onChange={(v) => setQty((q) => ({ ...q, [b.batch_id]: v ?? undefined }))} />; } },
      ]} footer={() => <span>{t('预估')}{T.SALES.money} <b className="mono">{money(est.toFixed(2))}</b>{t('（按原出库均重 × 原售价，收货时按实重结算）')}</span>} />
    </Modal>
  );
}

/** 新建采购退货：选供应商 → 从其按采购单收进的可用托盘里选件数 */
function PurchaseReturnEditor({ onClose }: { onClose: (no?: string) => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const supplierId: number | undefined = Form.useWatch('supplier_id', form);
  const suppliers = usePartners('SUPPLIER').data;
  const pallets = useQuery({ queryKey: ['ret-src', 'pallets', supplierId], enabled: !!supplierId,
    queryFn: () => api.get<List<{ balance_id: number; lpn_code: string; loc_code: string; batch_no: string; inbound_date: string; exp_date: string; sku_code: string; sku_name: string; available_qty: number; available_kg: string; unit_purchase_cost: string; po_no: string }>>(`/api/v1/returns-src/purchase-pallets?supplier_id=${supplierId}`), select: (d) => d.items });
  const [qty, setQty] = useState<Record<number, number | undefined>>({});
  const est = (pallets.data ?? []).reduce((a, p) => a.plus(qty[p.balance_id] ? D(p.available_kg).div(p.available_qty).times(qty[p.balance_id]!).times(p.unit_purchase_cost) : 0), D(0));
  const save = useMutation({
    mutationFn: (b: object) => api.post<{ return_no: string }>('/api/v1/returns', b),
    onSuccess: (r) => { message.success(t('已创建采购退货 {0}（草稿，待审批）', [r.return_no])); onClose(r.return_no); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    const lines = Object.entries(qty).filter(([, q]) => q && q > 0).map(([id, q]) => ({ balance_id: Number(id), qty: q }));
    if (!lines.length) return void message.error(t('请至少填写一个托盘的退货件数'));
    save.mutate({ direction: 'PURCHASE', reason: v.reason, remark: v.remark ?? '', lines });
  };
  return (
    <Modal title={t('新建采购退货')} open onCancel={() => onClose()} onOk={submit} okText={t('保存草稿')} confirmLoading={save.isPending} width={960} destroyOnClose>
      <Form form={form} layout="vertical" initialValues={{ reason: t('质量问题') }}>
        <Row gutter={12}>
          <Col span={10}><Form.Item name="supplier_id" label={t('供应商')} rules={[{ required: true, message: t('请选择供应商') }]}>
            <Select showSearch optionFilterProp="label" onChange={() => setQty({})} options={suppliers?.map((p) => ({ value: p.id, label: `${p.partner_code} ${p.partner_name}` }))} /></Form.Item></Col>
          <Col span={5}><Form.Item name="reason" label={t('退货原因')} rules={[{ required: true }]}><Select options={REASONS.map((r) => ({ value: r, label: t(r) }))} /></Form.Item></Col>
          <Col span={9}><Form.Item name="remark" label={t('备注')}><Input placeholder={t('如：到货抽检不合格')} /></Form.Item></Col>
        </Row>
      </Form>
      <Table size="small" rowKey="balance_id" pagination={false} scroll={{ y: 320 }} loading={pallets.isFetching} dataSource={pallets.data} locale={{ emptyText: supplierId ? t('该供应商没有可退的在库托盘') : t('先选择供应商') }} columns={[
        { title: t('商品'), render: (_, p) => `${p.sku_code} ${p.sku_name}` }, { title: t('托盘 / 库位'), render: (_, p) => <span className="mono" style={{ fontSize: 14 }}>{p.lpn_code}<br /><span style={{ color: '#94a3b8' }}>{p.loc_code}</span></span> },
        { title: t('采购单 / 到货'), render: (_, p) => <span className="mono" style={{ fontSize: 14 }}>{p.po_no}<br /><span style={{ color: '#94a3b8' }}>{p.inbound_date}</span></span> },
        { title: t('可用'), align: 'right', render: (_, p) => t('{0} 件 · {1} kg', [p.available_qty, Number(p.available_kg).toFixed(1)]) }, { title: t('采购价'), dataIndex: 'unit_purchase_cost', align: 'right', render: (v) => `¥${Number(v)}/kg` },
        { title: t('退货件数'), width: 130, render: (_, p) => <InputNumber min={0} max={p.available_qty} precision={0} style={{ width: '100%' }} value={qty[p.balance_id]} onChange={(v) => setQty((q) => ({ ...q, [p.balance_id]: v ?? undefined }))} /> },
      ]} footer={() => <span>{t('预估')}{T.PURCHASE.money} <b className="mono">{money(est.toFixed(2))}</b>{t('（审批时锁定库存，出库时按实重 × 采购价结算）')}</span>} />
    </Modal>
  );
}

/** 磅房过磅：销售退货收货（选待检库位）/ 采购退货出库 */
function WeighModal({ ret, lines, onClose }: { ret: Ret; lines: RetLine[]; onClose: (done?: boolean) => void }) {
  const { message } = App.useApp();
  const locations = useLocations().data;
  const sales = ret.direction === 'SALES';
  const [w, setW] = useState<Record<number, { net_kg?: string; location_id?: number }>>(() =>
    Object.fromEntries(lines.map((l) => [l.id, { net_kg: sales ? (l.est_kg ? D(l.est_kg).toFixed(3) : undefined) : l.locked_weight_kg ?? undefined }])));
  const key = useMemo(() => newIdemKey(), []);
  const total = lines.reduce((a, l) => a.plus(w[l.id]?.net_kg ? D(w[l.id].net_kg!).times(l.unit_price) : 0), D(0));
  const go = useMutation({
    mutationFn: (b: object) => api.post<{ amount: string }>(sales ? '/api/v1/returns/receive' : '/api/v1/returns/ship', b, key),
    onSuccess: (r) => { message.success(`${sales ? t('已收货入待检') : t('已出库退给供应商')}${t('，')}${T[ret.direction].money} ${money(r.amount)}`); onClose(true); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = () => {
    const bad = lines.find((l) => !w[l.id]?.net_kg || !D(w[l.id].net_kg!).greaterThan(0) || (sales && !w[l.id]?.location_id));
    if (bad) return void message.error(t('第 {0} 行：请填写净重{1}', [bad.line_no, sales ? t('并选择待检库位') : '']));
    go.mutate({ return_no: ret.return_no, lines: lines.map((l) => ({ line_id: l.id, net_kg: String(w[l.id].net_kg), location_id: w[l.id].location_id ?? 0, weight_source: 'SCALE_AUTO' })) });
  };
  return (
    <Modal title={`${T[ret.direction].act} · ${ret.return_no}`} open onCancel={() => onClose()} onOk={submit} okText={sales ? t('确认收货') : t('确认出库')} confirmLoading={go.isPending} width={880} destroyOnClose>
      <Alert type="info" showIcon style={{ marginBottom: 12 }} message={sales
        ? t('整单一次过磅。退回货物用新托盘号入待检库位（原批次、不可配货），库管质检后放行或报损；按实重 × 原售价冲减客户应收。')
        : t('整单一次过磅出库（尾箱干耗规则同销售出库）；按实重 × 采购价冲减供应商应付。')} />
      <Table<RetLine> size="small" rowKey="id" pagination={false} dataSource={lines} columns={[
        { title: '#', dataIndex: 'line_no', width: 36 }, { title: t('商品 / 批次'), render: (_, l) => <span>{l.sku_name}<br /><span className="mono" style={{ fontSize: 14, color: '#94a3b8' }}>{l.batch_no}</span></span> },
        ...(sales ? [] : [{ title: t('托盘'), dataIndex: 'lpn_code', render: (v: string) => <span className="mono">{v}</span> }]),
        { title: t('件数'), dataIndex: 'qty', align: 'right', render: (v) => t('{0} 件', [v]) },
        { title: sales ? t('参考重（原出库均重）') : t('锁定重'), align: 'right', render: (_, l) => <span className="mono" style={{ color: '#64748b' }}>{sales ? (l.est_kg ? Number(l.est_kg).toFixed(1) : '-') : Number(l.locked_weight_kg).toFixed(1)} kg</span> },
        { title: t('过磅净重 kg'), width: 140, render: (_, l) => <InputNumber<string> stringMode min="0.001" precision={3} style={{ width: '100%' }} value={w[l.id]?.net_kg} onChange={(v) => setW((x) => ({ ...x, [l.id]: { ...x[l.id], net_kg: v ?? undefined } }))} /> },
        ...(sales ? [{ title: t('待检库位'), width: 210, render: (_: unknown, l: RetLine) => <Select showSearch optionFilterProp="label" style={{ width: '100%' }} placeholder={t('选择库位')} value={w[l.id]?.location_id}
          onChange={(v) => setW((x) => ({ ...x, [l.id]: { ...x[l.id], location_id: v } }))}
          options={locations?.filter((loc) => !loc.is_locked && loc.loc_type !== 'STAGING' && zoneOk(l.req_temp_zone, loc.temp_zone)).map((loc) => ({ value: loc.id, label: `${loc.loc_code} · ${loc.room_name}` }))} /> }] : []),
        { title: t('金额'), align: 'right', render: (_, l) => <span className="mono">{w[l.id]?.net_kg ? money(D(w[l.id].net_kg!).times(l.unit_price).toFixed(2)) : '—'}</span> },
      ]} footer={() => <span>{T[ret.direction].money}{t('合计')} <b className="mono" style={{ fontSize: 15 }}>{money(total.toFixed(2))}</b></span>} />
    </Modal>
  );
}

export function ReturnsPage() {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const dirs = (['SALES', 'PURCHASE'] as Dir[]).filter((d) => (d === 'SALES' ? can('sales.view', 'inbound.receive', 'return.qc') : can('purchase.view', 'outbound.ship')));
  const [dir, setDir] = useState<Dir>(dirs[0] ?? 'SALES');
  const tx = T[dir];
  const [tab, setTab] = useState('OPEN');
  const statusQ = tab === 'OPEN' ? 'DRAFT,APPROVED,RECEIVED' : tab === 'DONE' ? 'COMPLETED,CANCELLED' : '';
  const list = useQuery({ queryKey: ['returns', dir, statusQ], queryFn: () => api.get<List<Ret>>(`/api/v1/returns?direction=${dir}&status=${statusQ}`), select: (d) => d.items });
  const all = useQuery({ queryKey: ['returns', dir, 'all'], queryFn: () => api.get<List<Ret>>(`/api/v1/returns?direction=${dir}`), select: (d) => d.items });
  const [sel, setSel] = useState<string | null>(null);
  const ret = (all.data ?? []).find((r) => r.return_no === sel);
  const lines = useQuery({ queryKey: ['returns', 'lines', sel], enabled: !!sel, queryFn: () => api.get<List<RetLine>>(`/api/v1/returns/${sel}/lines`), select: (d) => d.items });
  const [creating, setCreating] = useState(false);
  const [weighing, setWeighing] = useState(false);
  const refresh = () => { qc.invalidateQueries({ queryKey: ['returns'] }); qc.invalidateQueries({ queryKey: ['ret-src'] }); qc.invalidateQueries({ queryKey: ['ledger'] }); };
  const act = useMutation({
    mutationFn: (b: { return_no: string; action: string }) => api.post('/api/v1/returns/action', b),
    onSuccess: (_, b) => { message.success(b.action === 'approve' ? (dir === 'PURCHASE' ? t('已审批，退货库存已锁定') : t('已审批，可在磅房收货')) : t('已作废')); refresh(); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const qcm = useMutation({
    mutationFn: (b: { return_no: string; line_id: number; result: string; remark?: string }) => api.post<{ completed: boolean }>('/api/v1/returns/qc', b),
    onSuccess: (r, b) => { message.success(`${b.result === 'PASS' ? t('已放行入可售') : t('已报损核销')}${r.completed ? t('，退货单已完成') : ''}`); refresh(); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const askFail = (l: RetLine) => {
    let remark = '';
    modal.confirm({ title: t('报损 {0}？', [l.lpn_code]), okText: t('确认报损'), okButtonProps: { danger: true },
      content: <><Alert type="warning" showIcon style={{ margin: '8px 0' }} message={t('按托盘当前 {0} 件 / {1} kg 全部核销，计入批次报损（不再销售）。', [l.qty, Number(l.weight_kg).toFixed(1)])} />
        <Input.TextArea rows={2} placeholder={t('报损原因（必填），如：外箱压塌、解冻')} onChange={(e) => { remark = e.target.value; }} /></>,
      onOk: () => (remark.trim() ? qcm.mutateAsync({ return_no: ret!.return_no, line_id: l.id, result: 'FAIL', remark }) : (message.error(t('请填写报损原因')), Promise.reject())) });
  };
  const me = auth.user()?.name;
  const canEdit = can(dir === 'SALES' ? 'sales.edit' : 'purchase.edit'), canApprove = can(dir === 'SALES' ? 'sales.approve' : 'purchase.approve');
  const canWeigh = can(dir === 'SALES' ? 'inbound.receive' : 'outbound.ship'), canQC = can('return.qc');
  const month = (all.data ?? []).filter((r) => r.done_at && dayjs(r.done_at).isSame(dayjs(), 'month'));
  const kpi = {
    draft: (all.data ?? []).filter((r) => r.status === 'DRAFT').length, approved: (all.data ?? []).filter((r) => r.status === 'APPROVED').length,
    qc: (all.data ?? []).reduce((a, r) => a + r.qc_pending, 0), amt: month.reduce((a, r) => a.plus(r.amount ?? 0), D(0)), fail: month.reduce((a, r) => a + r.qc_fail, 0),
  };
  const print = () => {
    if (!ret || !lines.data) return;
    printHtml(`${tx.name} ${ret.return_no}`, `<h2>${tx.name}${t('单')}</h2>
      <div class="meta"><span>${t('单号：')}${esc(ret.return_no)}</span><span>${tx.who}${t('：')}${esc(ret.partner_name)}</span><span>${dir === 'SALES' ? t('原出库单') : t('采购单')}${t('：')}${esc(ret.ref_order_no ?? '-')}</span><span>${t('原因：')}${esc(t(ret.reason))}</span></div>
      <table><thead><tr><th>#</th><th>${t('商品')}</th><th>${t('批次')}</th><th>${t('件数')}</th><th>${t('单价 元/kg')}</th><th>${t('实重 kg')}</th><th>${t('金额')}</th>${dir === 'SALES' ? t('<th>质检</th>') : ''}</tr></thead><tbody>
      ${lines.data.map((l) => `<tr><td>${l.line_no}</td><td>${esc(l.sku_name)}</td><td>${esc(l.batch_no)}</td><td class="r">${l.qty}</td><td class="r">${esc(l.unit_price)}</td><td class="r">${esc(l.weight_kg ?? '')}</td><td class="r">${esc(l.amount ?? '')}</td>${dir === 'SALES' ? `<td>${l.qc_result === 'PASS' ? t('放行') : l.qc_result === 'FAIL' ? t('报损：') + esc(l.qc_remark ?? '') : t('待检')}</td>` : ''}</tr>`).join('')}
      </tbody><tfoot><tr><td colspan="6">${tx.money}${t('合计')}</td><td class="r">${esc(ret.amount ?? '')}</td>${dir === 'SALES' ? '<td></td>' : ''}</tr></tfoot></table>
      <div class="meta"><span>${t('建单：')}${esc(ret.created_by)}</span><span>${t('审批：')}${esc(ret.approved_by ?? '')}</span><span>${dir === 'SALES' ? t('收货') : t('出库')}${t('：')}${esc(ret.done_by ?? '')}</span><span>${tx.who}${t('签收：')}</span></div>`);
  };
  const steps = dir === 'SALES' ? [t('草稿'), t('已审批'), t('已收货待检'), t('已完成')] : [t('草稿'), t('已审批（锁库存）'), t('已出库')];
  const cur = ret ? (dir === 'SALES' ? { DRAFT: 0, APPROVED: 1, RECEIVED: 2, COMPLETED: 3, CANCELLED: 0 } : { DRAFT: 0, APPROVED: 1, COMPLETED: 2, CANCELLED: 0 } as Record<string, number>)[ret.status] ?? 0 : 0;
  return (
    <div className="page">
      <PageHead title={t('退货管理')} sub={dir === 'SALES' ? t('客户退回：业务建单 → 审批 → 磅房过磅收入待检（不可配货）→ 库管质检放行 / 报损；收货时按实重 × 原售价自动冲减应收')
        : t('退给供应商：采购选在库托盘建单 → 审批锁定库存 → 磅房过磅出库；按实重 × 采购价自动冲减应付')}
        extra={<Space>{dirs.length > 1 && <Segmented value={dir} onChange={(v) => { setDir(v as Dir); setSel(null); }} options={[{ label: t('销售退货'), value: 'SALES' }, { label: t('采购退货'), value: 'PURCHASE' }]} />}
          {canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => setCreating(true)}>{t('新建')}{tx.name}</Button>}</Space>} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<RollbackOutlined />} color="#64748b" label={t('待审批')} value={kpi.draft} unit={t('张')} /></Col>
        <Col span={6}><Kpi icon={dir === 'SALES' ? <ImportOutlined /> : <ExportOutlined />} color="#1062d6" label={dir === 'SALES' ? t('待收货') : t('待出库')} value={kpi.approved} unit={t('张')} /></Col>
        {dir === 'SALES'
          ? <Col span={6}><Kpi icon={<ExperimentOutlined />} color={kpi.qc ? '#d97706' : '#64748b'} label={t('待质检托盘')} value={kpi.qc} unit={t('托')} foot={t('本月报损 {0} 托', [kpi.fail])} /></Col>
          : <Col span={6}><Kpi icon={<ExportOutlined />} color="#64748b" label={t('本月已退')} value={month.length} unit={t('张')} /></Col>}
        <Col span={6}><Kpi icon={<CheckCircleOutlined />} color="#16a34a" label={t('本月{0}', [tx.money])} value={money(kpi.amt.toFixed(0))} /></Col>
      </Row>
      <Card size="small" title={<Segmented value={tab} onChange={(v) => setTab(v as string)} options={[{ label: t('进行中'), value: 'OPEN' }, { label: t('已完结'), value: 'DONE' }, { label: t('全部'), value: 'ALL' }]} />}>
        <Table<Ret> size="small" rowKey="return_no" loading={list.isLoading} dataSource={list.data} pagination={{ pageSize: 15, showSizeChanger: false }}
          onRow={(r) => ({ onClick: () => setSel(r.return_no), style: { cursor: 'pointer' } })} rowClassName={(r) => (r.return_no === sel ? 'ant-table-row-selected' : '')}
          locale={{ emptyText: <Empty description={t('没有{0}{1}', [tab === 'OPEN' ? t('进行中的') : '', tx.name])} /> }} columns={[
            { title: t('退货单号'), dataIndex: 'return_no', render: (v) => <span className="mono">{v}</span> },
            { title: tx.who, dataIndex: 'partner_name' }, { title: t('商品'), dataIndex: 'sku_names', ellipsis: true },
            { title: dir === 'SALES' ? t('原出库单') : t('采购单'), dataIndex: 'ref_order_no', render: (v) => <span className="mono" style={{ fontSize: 14 }}>{v ?? '-'}</span> },
            { title: t('原因'), dataIndex: 'reason', render: (v) => <Tag bordered={false}>{t(v)}</Tag> },
            { title: t('状态'), dataIndex: 'status', render: (v, r) => <Space size={4}><Badge status={STATUS[v]?.badge} text={dir === 'PURCHASE' && v === 'COMPLETED' ? t('已出库') : STATUS[v]?.label} />
              {r.qc_pending > 0 && <Tag color="orange" bordered={false}>{t('待检')} {r.qc_pending}</Tag>}{r.qc_fail > 0 && <Tag color="red" bordered={false}>{t('报损')} {r.qc_fail}</Tag>}</Space> },
            { title: t('件数'), dataIndex: 'qty', align: 'right' }, { title: t('实重 kg'), dataIndex: 'weight_kg', align: 'right', render: (v) => (Number(v) ? Number(v).toFixed(1) : '—') },
            { title: tx.money, dataIndex: 'amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> },
            { title: t('建单'), render: (_, r) => <span style={{ fontSize: 14 }}>{r.created_by}<br /><span style={{ color: '#94a3b8' }}>{dayjs(r.created_at).format('MM-DD HH:mm')}</span></span> },
          ]} />
      </Card>
      <Drawer width={900} open={!!ret} onClose={() => setSel(null)} mask={false} title={ret && <Space>{tx.name} <span className="mono">{ret.return_no}</span><Badge status={STATUS[ret.status]?.badge} text={STATUS[ret.status]?.label} /></Space>}
        extra={ret && <Space>
          <Button icon={<PrinterOutlined />} onClick={print}>{t('打印')}</Button>
          {ret.status === 'DRAFT' && canApprove && <Tooltip title={ret.created_by === me ? t('不能审批自己建的退货单（超级管理员除外）') : ''}>
            <Button type="primary" icon={<CheckOutlined />} loading={act.isPending} onClick={() => act.mutate({ return_no: ret.return_no, action: 'approve' })}>{t('审批通过')}</Button></Tooltip>}
          {ret.status === 'APPROVED' && canWeigh && <Button type="primary" icon={dir === 'SALES' ? <ImportOutlined /> : <ExportOutlined />} onClick={() => setWeighing(true)} disabled={!lines.data}>{tx.act}</Button>}
          {(ret.status === 'DRAFT' || ret.status === 'APPROVED') && (canEdit || canApprove) &&
            <Button danger icon={<StopOutlined />} onClick={() => modal.confirm({ title: t('作废 {0}？', [ret.return_no]), content: dir === 'PURCHASE' && ret.status === 'APPROVED' ? t('将释放已锁定的库存。') : undefined, okButtonProps: { danger: true }, onOk: () => act.mutateAsync({ return_no: ret.return_no, action: 'cancel' }) })}>{t('作废')}</Button>}
        </Space>}>
        {ret && <>
          <Steps size="small" current={cur} status={ret.status === 'CANCELLED' ? 'error' : undefined} style={{ marginBottom: 16 }} items={steps.map((s, i) => ({ title: ret.status === 'CANCELLED' && i === 0 ? t('已作废') : s,
            description: [ret.created_by, ret.approved_by ?? '', ret.done_by ?? '', ''][i] }))} />
          <Descriptions size="small" column={3} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item label={tx.who}>{ret.partner_name}</Descriptions.Item>
            <Descriptions.Item label={dir === 'SALES' ? t('原出库单') : t('采购单')}><span className="mono">{ret.ref_order_no ?? '-'}</span></Descriptions.Item>
            <Descriptions.Item label={tx.money}><b>{money(ret.amount)}</b></Descriptions.Item>
            <Descriptions.Item label={t('退货原因')}>{t(ret.reason)}</Descriptions.Item><Descriptions.Item label={t('备注')} span={2}>{ret.remark ?? '-'}</Descriptions.Item>
          </Descriptions>
          {ret.status === 'RECEIVED' && <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={t('还有 {0} 个托盘待质检：待检托盘不参与配货，质检放行后才能再次销售。{1}', [ret.qc_pending, canQC ? '' : t('（需库管「退货质检」权限）')])} />}
          <Table<RetLine> size="small" rowKey="id" pagination={false} loading={lines.isLoading} dataSource={lines.data} columns={[
            { title: '#', dataIndex: 'line_no', width: 36 },
            { title: t('商品 / 批次'), render: (_, l) => <span>{l.sku_name}<br /><span className="mono" style={{ fontSize: 14, color: '#94a3b8' }}>{l.batch_no} {t('· 到期')} {l.exp_date}</span></span> },
            { title: t('件数'), dataIndex: 'qty', align: 'right', width: 60 }, { title: dir === 'SALES' ? t('原售价') : t('采购价'), dataIndex: 'unit_price', align: 'right', width: 100, render: (v) => <span style={{ whiteSpace: 'nowrap' }}>¥{Number(v)}/kg</span> },
            { title: t('实重 kg'), align: 'right', width: 110, render: (_, l) => (l.weight_kg ? <span className="mono">{Number(l.weight_kg).toFixed(3)}</span>
              : <span style={{ color: '#94a3b8' }}>{l.locked_weight_kg ? t('锁定 {0}', [Number(l.locked_weight_kg).toFixed(1)]) : l.est_kg ? t('约 {0}', [Number(l.est_kg).toFixed(1)]) : '—'}</span>) },
            { title: t('金额'), dataIndex: 'amount', align: 'right', width: 110, render: (v) => <span className="mono" style={{ whiteSpace: 'nowrap' }}>{money(v)}</span> },
            { title: t('托盘 / 库位'), width: 230, render: (_, l) => (l.lpn_code ? <span className="mono" style={{ fontSize: 14, whiteSpace: 'nowrap' }}>{l.lpn_code}<br /><span style={{ color: '#94a3b8' }}>{l.loc_code ?? ''}</span></span> : '—') },
            ...(dir === 'SALES' ? [{ title: t('质检'), width: 170, render: (_: unknown, l: RetLine) => l.qc_result
              ? <Tooltip title={`${l.qc_by ?? ''}${l.qc_remark ? t('：') + l.qc_remark : ''}`}><Tag color={l.qc_result === 'PASS' ? 'green' : 'red'}>{l.qc_result === 'PASS' ? t('已放行') : t('已报损')}</Tag></Tooltip>
              : ret.status === 'RECEIVED' ? (canQC ? <Space size={4}>
                  <Button size="small" icon={<CheckCircleOutlined />} loading={qcm.isPending} onClick={() => qcm.mutate({ return_no: ret.return_no, line_id: l.id, result: 'PASS' })}>{t('放行')}</Button>
                  <Button size="small" danger icon={<CloseCircleOutlined />} onClick={() => askFail(l)}>{t('报损')}</Button></Space> : <Tag color="orange">{t('待检')}</Tag>)
              : <span style={{ color: '#cbd5e1' }}>—</span> }] : []),
          ]} />
          {dir === 'SALES' && ret.status !== 'DRAFT' && ret.status !== 'APPROVED' && ret.status !== 'CANCELLED' && <Typography.Paragraph type="secondary" style={{ marginTop: 10, fontSize: 14 }}>
            {t('已按实重 × 原售价生成「退货冲抵」，在往来账款中按到期日先后冲减该客户应收；冲不完的部分作为客户余额，冲抵后续单据。')}</Typography.Paragraph>}
        </>}
      </Drawer>
      {creating && (dir === 'SALES' ? <SalesReturnEditor onClose={(no) => { setCreating(false); if (no) { refresh(); setTab('OPEN'); setSel(no); } }} />
        : <PurchaseReturnEditor onClose={(no) => { setCreating(false); if (no) { refresh(); setTab('OPEN'); setSel(no); } }} />)}
      {weighing && ret && lines.data && <WeighModal ret={ret} lines={lines.data} onClose={(done) => { setWeighing(false); if (done) refresh(); }} />}
    </div>
  );
}
