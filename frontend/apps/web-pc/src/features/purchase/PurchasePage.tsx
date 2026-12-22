import { useEffect, useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Col, DatePicker, Descriptions, Drawer, Empty, Form, Input, InputNumber, Modal, Progress, Row, Segmented, Select, Space, Steps, Table, Tag, Tooltip, Typography } from 'antd';
import { CheckOutlined, CloseCircleOutlined, DeleteOutlined, EditOutlined, PlusOutlined, PrinterOutlined, ShoppingCartOutlined, StopOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { D } from '@cold/shared-core';
import { api, auth, can, type List } from '../../api/client';
import { useActiveSkus, useOwners, usePartners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { esc, printHtml } from '../../lib/printHtml';
import { t, locale } from '../../i18n';

interface PO {
  po_no: string; status: string; order_date: string; expected_date: string | null; remark: string | null; close_reason: string | null; owner_id: number; owner_name: string;
  supplier_id: number; supplier_name: string; created_by: string; approved_by: string | null; approved_at: string | null; created_at: string;
  line_count: number; order_qty: number; received_qty: number; est_amount: string; received_amount: string; overdue: boolean;
}
interface POLine { id: number; line_no: number; sku_id: number; sku_code: string; sku_name: string; std_unit_weight_kg: string; order_qty: number; est_weight_kg: string;
  unit_price: string; received_qty: number; received_weight_kg: string; est_amount: string; received_amount: string }
interface Receipt { batch_no: string; inbound_order_no: string; inbound_date: string; init_qty: number; init_weight_kg: string; sku_name: string; line_no: number;
  cargo_center_temp_c: string; temp_override_by: string | null }
interface Detail { lines: { items?: POLine[] } | POLine[]; receipts: { items?: Receipt[] } | Receipt[] }

export const PO_STATUS: Record<string, { label: string; color: string; badge: 'default' | 'processing' | 'success' | 'warning' | 'error' }> = {
  DRAFT: { label: t('草稿'), color: 'default', badge: 'default' }, APPROVED: { label: t('已审批'), color: 'blue', badge: 'processing' },
  PARTIAL: { label: t('部分到货'), color: 'orange', badge: 'warning' }, RECEIVED: { label: t('已收齐'), color: 'green', badge: 'success' },
  CLOSED: { label: t('已关闭'), color: 'default', badge: 'default' }, CANCELLED: { label: t('已作废'), color: 'default', badge: 'error' },
};
const money = (v: string | number) => `¥${Number(v).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
const asArr = <T,>(x: { items?: T[] } | T[] | undefined): T[] => (Array.isArray(x) ? x : x?.items ?? []);

type EditLine = { key: number; sku_id?: number; order_qty?: number; unit_price?: string };
let lineKey = 1;

function POEditor({ po, onClose }: { po: Partial<PO> & { lines?: POLine[] }; onClose: (saved?: string) => void }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const owners = useOwners().data?.filter((o) => o.is_self_operated);
  const ownerId: number | undefined = Form.useWatch('owner_id', form);
  // 货主列表异步加载：到了再补默认值（表单 initialValues 只在首次渲染生效）
  useEffect(() => { if (!form.getFieldValue('owner_id') && (po.owner_id ?? owners?.[0]?.id)) form.setFieldValue('owner_id', po.owner_id ?? owners?.[0]?.id); }, [owners, po.owner_id, form]);
  const skus = useActiveSkus(ownerId).data;
  const suppliers = usePartners('SUPPLIER').data?.filter((p) => p.status === 1);
  const [lines, setLines] = useState<EditLine[]>(() => (po.lines?.length ? po.lines.map((l) => ({ key: lineKey++, sku_id: l.sku_id, order_qty: l.order_qty, unit_price: l.unit_price }))
    : [{ key: lineKey++ }]));
  const set = (k: number, patch: Partial<EditLine>) => setLines((ls) => ls.map((l) => (l.key === k ? { ...l, ...patch } : l)));
  const est = (l: EditLine) => { const s = skus?.find((x) => x.id === l.sku_id); return s && l.order_qty ? D(s.std_unit_weight_kg).times(l.order_qty) : D(0); };
  const total = lines.reduce((a, l) => a.plus(est(l).times(l.unit_price || 0)), D(0));
  const save = useMutation({
    mutationFn: (b: object) => api.post<{ po_no: string }>('/api/v1/purchase/orders', b),
    onSuccess: (r) => { message.success(po.po_no ? t('采购单已保存') : t('已创建采购单 {0}（草稿，待审批）', [r.po_no])); onClose(r.po_no); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    const ok = lines.filter((l) => l.sku_id || l.order_qty || l.unit_price);
    if (!ok.length) return void message.error(t('请至少填写一行商品'));
    const bad = ok.findIndex((l) => !l.sku_id || !l.order_qty || !D(l.unit_price || 0).greaterThan(0));
    if (bad >= 0) return void message.error(t('第 {0} 行：商品、件数、单价都要填写', [bad + 1]));
    save.mutate({ po_no: po.po_no ?? '', owner_id: ownerId, supplier_id: v.supplier_id, expected_date: v.expected_date?.format('YYYY-MM-DD') ?? '', remark: v.remark ?? '',
      lines: ok.map((l) => ({ sku_id: l.sku_id, order_qty: l.order_qty, unit_price: String(l.unit_price) })) });
  };
  return (
    <Modal title={po.po_no ? t('编辑采购单 {0}', [po.po_no]) : t('新建采购单')} open onCancel={() => onClose()} onOk={submit} confirmLoading={save.isPending} width={900} okText={t('保存草稿')} destroyOnClose>
      <Form form={form} layout="vertical" initialValues={{ owner_id: po.owner_id ?? owners?.[0]?.id, supplier_id: po.supplier_id, expected_date: po.expected_date ? dayjs(po.expected_date) : dayjs().add(3, 'day'), remark: po.remark }}>
        <Row gutter={12}>
          <Col span={6}><Form.Item name="owner_id" label={t('采购主体（自营）')} rules={[{ required: true }]}>
            <Select options={owners?.map((o) => ({ value: o.id, label: o.owner_name }))} onChange={() => setLines([{ key: lineKey++ }])} /></Form.Item></Col>
          <Col span={8}><Form.Item name="supplier_id" label={t('供应商')} rules={[{ required: true, message: t('请选择供应商') }]}>
            <Select showSearch optionFilterProp="label" placeholder={t('选择供应商')} options={suppliers?.map((p) => ({ value: p.id, label: `${p.partner_code} ${p.partner_name}` }))}
              notFoundContent={t('没有可用供应商，请先在「基础资料 → 供应商与客户」新增')} /></Form.Item></Col>
          <Col span={4}><Form.Item name="expected_date" label={t('预计到货')}><DatePicker style={{ width: '100%' }} /></Form.Item></Col>
          <Col span={6}><Form.Item name="remark" label={t('备注')}><Input /></Form.Item></Col>
        </Row>
      </Form>
      <Table<EditLine> size="small" rowKey="key" pagination={false} dataSource={lines} columns={[
        { title: '#', width: 36, render: (_, __, i) => i + 1 },
        { title: t('商品'), render: (_, l) => <Select showSearch optionFilterProp="label" style={{ width: '100%' }} value={l.sku_id} placeholder={t('编码 / 名称')}
          options={skus?.map((s) => ({ value: s.id, label: `${s.sku_code} ${s.sku_name}` }))} onChange={(v) => set(l.key, { sku_id: v })} /> },
        { title: t('件数'), width: 110, render: (_, l) => <InputNumber min={1} precision={0} style={{ width: '100%' }} value={l.order_qty} onChange={(v) => set(l.key, { order_qty: v ?? undefined })} /> },
        { title: t('单价 元/kg'), width: 120, render: (_, l) => <InputNumber<string> min="0" stringMode style={{ width: '100%' }} value={l.unit_price} onChange={(v) => set(l.key, { unit_price: v ?? undefined })} /> },
        { title: <Tooltip title={t('件数 × 标准件重，按实重结算')}>{t('预估重量')}</Tooltip>, width: 110, align: 'right', render: (_, l) => <span className="mono">{est(l).toFixed(0)} kg</span> },
        { title: t('预估金额'), width: 120, align: 'right', render: (_, l) => <span className="mono">{money(est(l).times(l.unit_price || 0).toFixed(2))}</span> },
        { title: '', width: 40, render: (_, l) => <Button size="small" type="text" danger icon={<DeleteOutlined />} disabled={lines.length === 1} onClick={() => setLines((ls) => ls.filter((x) => x.key !== l.key))} /> },
      ]} footer={() => (
        <Space style={{ width: '100%', justifyContent: 'space-between' }}>
          <Button size="small" icon={<PlusOutlined />} onClick={() => setLines((ls) => [...ls, { key: lineKey++ }])}>{t('添加商品')}</Button>
          <span>{t('预估合计')} <b className="mono" style={{ fontSize: 16 }}>{money(total.toFixed(2))}</b></span>
        </Space>)} />
      <Typography.Text type="secondary" style={{ fontSize: 14 }}>{t('冷链按件下单、按到货实重结算：到货入库时单价以本单为准，件数不能超过未到数量。保存后为草稿，须由其他有审批权限的人审批后才能收货。')}</Typography.Text>
    </Modal>
  );
}

export function PurchasePage() {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const [tab, setTab] = useState('OPEN');
  const statusQ = tab === 'OPEN' ? 'DRAFT,APPROVED,PARTIAL' : tab === 'DONE' ? 'RECEIVED,CLOSED,CANCELLED' : '';
  const [supplierId, setSupplierId] = useState<number>();
  const list = useQuery({ queryKey: ['pos', statusQ, supplierId], queryFn: () => api.get<List<PO>>(`/api/v1/purchase/orders?status=${statusQ}&supplier_id=${supplierId ?? 0}`), select: (d) => d.items });
  const all = useQuery({ queryKey: ['pos', 'kpi'], queryFn: () => api.get<List<PO>>('/api/v1/purchase/orders?status=DRAFT,APPROVED,PARTIAL'), select: (d) => d.items });
  const suppliers = usePartners('SUPPLIER').data;
  const [sel, setSel] = useState<string | null>(null);
  const po = (list.data ?? []).find((p) => p.po_no === sel) ?? (all.data ?? []).find((p) => p.po_no === sel);
  const detail = useQuery({ queryKey: ['po', sel], enabled: !!sel, queryFn: () => api.get<Detail>(`/api/v1/purchase/orders/${sel}`) });
  const lines = asArr<POLine>(detail.data?.lines), receipts = asArr<Receipt>(detail.data?.receipts);
  const [editing, setEditing] = useState<(Partial<PO> & { lines?: POLine[] }) | null>(null);
  const [closing, setClosing] = useState<PO | null>(null);
  const [cform] = Form.useForm();
  const me = auth.user()?.name;
  const canEdit = can('purchase.edit'), canApprove = can('purchase.approve');

  const act = useMutation({
    mutationFn: (b: { po_no: string; action: string; reason?: string }) => api.post('/api/v1/purchase/orders/action', b),
    onSuccess: (_, b) => { message.success({ approve: t('已审批，可以收货'), cancel: t('已作废'), close: t('已关闭') }[b.action]); setClosing(null); qc.invalidateQueries({ queryKey: ['pos'] }); qc.invalidateQueries({ queryKey: ['po'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const kpi = useMemo(() => {
    const xs = all.data ?? [];
    const pending = xs.filter((p) => p.status === 'DRAFT'), transit = xs.filter((p) => p.status !== 'DRAFT');
    return { pending: pending.length, transit: transit.length, overdue: transit.filter((p) => p.overdue).length,
      transitAmt: transit.reduce((a, p) => a.plus(D(p.est_amount).minus(p.received_amount)), D(0)) };
  }, [all.data]);

  const print = () => {
    if (!po) return;
    printHtml(t('采购单 {0}', [po.po_no]), `<h2>${t('采购订单')}</h2>
      <div class="meta"><span>${t('单号：')}${esc(po.po_no)}</span><span>${t('供应商：')}${esc(po.supplier_name)}</span><span>${t('下单日期：')}${esc(po.order_date)}</span><span>${t('预计到货：')}${esc(po.expected_date ?? '-')}</span></div>
      <table><thead><tr><th>#</th><th>${t('商品')}</th><th>${t('件数')}</th><th>${t('预估重量 kg')}</th><th>${t('单价 元/kg')}</th><th>${t('预估金额')}</th></tr></thead><tbody>
      ${lines.map((l) => `<tr><td>${l.line_no}</td><td>${esc(l.sku_code)} ${esc(l.sku_name)}</td><td class="r">${l.order_qty}</td><td class="r">${esc(l.est_weight_kg)}</td><td class="r">${esc(l.unit_price)}</td><td class="r">${esc(l.est_amount)}</td></tr>`).join('')}
      </tbody><tfoot><tr><td colspan="5">${t('合计（按到货实重结算）')}</td><td class="r">${esc(po.est_amount)}</td></tr></tfoot></table>
      <div class="meta"><span>${t('下单：')}${esc(po.created_by)}</span><span>${t('审批：')}${esc(po.approved_by ?? t('未审批'))}</span></div>`);
  };

  const step = po ? { DRAFT: 0, APPROVED: 1, PARTIAL: 2, RECEIVED: 3, CLOSED: 3, CANCELLED: 0 }[po.status] ?? 0 : 0;
  return (
    <div className="page">
      <PageHead title={t('采购订单')} sub={t('自营进货：采购下单 → 审批 → 月台按单收货（单价、供应商以订单为准，件数不超订）→ 收齐自动完结；少送可关闭')}
        extra={canEdit && <Button type="primary" icon={<PlusOutlined />} onClick={() => setEditing({})}>{t('新建采购单')}</Button>} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<EditOutlined />} color="#64748b" label={t('待审批')} value={kpi.pending} unit={t('张')} /></Col>
        <Col span={6}><Kpi icon={<ShoppingCartOutlined />} color="#1062d6" label={t('在途采购单')} value={kpi.transit} unit={t('张')} /></Col>
        <Col span={6}><Kpi icon={<ShoppingCartOutlined />} color="#0891b2" label={t('在途未到金额（预估）')} value={money(kpi.transitAmt.toFixed(0))} /></Col>
        <Col span={6}><Kpi icon={<CloseCircleOutlined />} color={kpi.overdue ? '#dc2626' : '#64748b'} label={t('逾期未到')} value={kpi.overdue} unit={t('张')} foot={t('已过预计到货日仍未收齐')} /></Col>
      </Row>
      <Card size="small" title={<Segmented value={tab} onChange={(v) => setTab(v as string)} options={[{ label: t('进行中'), value: 'OPEN' }, { label: t('已完结'), value: 'DONE' }, { label: t('全部'), value: 'ALL' }]} />}
        extra={<Select allowClear placeholder={t('按供应商')} style={{ width: 220 }} value={supplierId} onChange={setSupplierId} options={suppliers?.map((p) => ({ value: p.id, label: p.partner_name }))} />}>
        <Table<PO> size="small" rowKey="po_no" loading={list.isLoading} dataSource={list.data} pagination={{ pageSize: 15, showSizeChanger: false }}
          onRow={(r) => ({ onClick: () => setSel(r.po_no), style: { cursor: 'pointer' } })} rowClassName={(r) => (r.po_no === sel ? 'ant-table-row-selected' : '')}
          locale={{ emptyText: <Empty description={tab === 'OPEN' ? t('没有进行中的采购单') : t('暂无采购单')} /> }}
          columns={[
            { title: t('采购单号'), dataIndex: 'po_no', render: (v) => <span className="mono">{v}</span> },
            { title: t('供应商'), dataIndex: 'supplier_name' },
            { title: t('状态'), dataIndex: 'status', render: (v, r) => <Space size={4}><Badge status={PO_STATUS[v]?.badge} text={PO_STATUS[v]?.label} />{r.overdue && <Tag color="red" bordered={false}>{t('逾期')}</Tag>}</Space> },
            { title: t('下单 / 预计到货'), render: (_, r) => <span className="mono" style={{ fontSize: 14 }}>{r.order_date} → {r.expected_date ?? '-'}</span> },
            { title: t('到货进度'), width: 180, render: (_, r) => <Tooltip title={t('{0} / {1} 件', [r.received_qty, r.order_qty])}>
              <Progress size="small" style={{ margin: 0 }} percent={Math.round((r.received_qty / Math.max(1, r.order_qty)) * 100)} status={r.status === 'CLOSED' ? 'exception' : r.status === 'RECEIVED' ? 'success' : 'active'} /></Tooltip> },
            { title: t('预估金额'), dataIndex: 'est_amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
            { title: t('到货金额'), dataIndex: 'received_amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> },
            { title: t('下单人'), dataIndex: 'created_by' },
          ]} />
      </Card>
      <Drawer width={820} open={!!sel} onClose={() => setSel(null)} mask={false} title={po && <Space>{t('采购单')} <span className="mono">{po.po_no}</span><Tag color={PO_STATUS[po.status]?.color}>{PO_STATUS[po.status]?.label}</Tag></Space>}
        extra={po && <Space>
          <Button icon={<PrinterOutlined />} onClick={print}>{t('打印')}</Button>
          {po.status === 'DRAFT' && canEdit && <Button icon={<EditOutlined />} onClick={() => setEditing({ ...po, lines })}>{t('编辑')}</Button>}
          {po.status === 'DRAFT' && canApprove && <Tooltip title={po.created_by === me ? t('不能审批自己下的单（超级管理员除外）') : ''}>
            <Button type="primary" icon={<CheckOutlined />} loading={act.isPending} onClick={() => act.mutate({ po_no: po.po_no, action: 'approve' })}>{t('审批通过')}</Button></Tooltip>}
          {(po.status === 'DRAFT' || (po.status === 'APPROVED' && po.received_qty === 0)) && (canEdit || canApprove) &&
            <Button danger icon={<StopOutlined />} onClick={() => modal.confirm({ title: t('作废采购单 {0}？', [po.po_no]), okButtonProps: { danger: true }, onOk: () => act.mutateAsync({ po_no: po.po_no, action: 'cancel' }) })}>{t('作废')}</Button>}
          {(po.status === 'APPROVED' || po.status === 'PARTIAL') && canApprove && <Button icon={<CloseCircleOutlined />} onClick={() => { cform.resetFields(); setClosing(po); }}>{t('关闭')}</Button>}
        </Space>}>
        {po && <>
          <Steps size="small" current={step} status={po.status === 'CANCELLED' || po.status === 'CLOSED' ? 'error' : undefined} style={{ marginBottom: 16 }} items={[
            { title: t('草稿'), description: po.created_by }, { title: t('已审批'), description: po.approved_by ?? '' },
            { title: t('到货中'), description: t('{0}/{1} 件', [po.received_qty, po.order_qty]) }, { title: po.status === 'CLOSED' ? t('已关闭') : po.status === 'CANCELLED' ? t('已作废') : t('已收齐') }]} />
          {po.close_reason && <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={`${PO_STATUS[po.status]?.label}${t('：')}${po.close_reason}`} />}
          <Descriptions size="small" column={3} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item label={t('供应商')}>{po.supplier_name}</Descriptions.Item><Descriptions.Item label={t('采购主体')}>{po.owner_name}</Descriptions.Item>
            <Descriptions.Item label={t('预计到货')}>{po.expected_date ?? '-'}{po.overdue && <Tag color="red" bordered={false} style={{ marginLeft: 6 }}>{t('逾期')}</Tag>}</Descriptions.Item>
            <Descriptions.Item label={t('预估金额')}>{money(po.est_amount)}</Descriptions.Item><Descriptions.Item label={t('已到货金额')}><b>{money(po.received_amount)}</b></Descriptions.Item>
            <Descriptions.Item label={t('备注')}>{po.remark ?? '-'}</Descriptions.Item>
          </Descriptions>
          <Table<POLine> size="small" rowKey="id" pagination={false} loading={detail.isLoading} dataSource={lines} columns={[
            { title: '#', dataIndex: 'line_no', width: 36 }, { title: t('商品'), render: (_, l) => `${l.sku_code} ${l.sku_name}` },
            { title: t('订购'), dataIndex: 'order_qty', align: 'right', render: (v) => t('{0} 件', [v]) }, { title: t('单价'), dataIndex: 'unit_price', align: 'right', render: (v) => `¥${Number(v)}/kg` },
            { title: t('已到'), align: 'right', render: (_, l) => <span style={{ color: l.received_qty >= l.order_qty ? '#16a34a' : undefined }}>{l.received_qty} {t('件 ·')} {Number(l.received_weight_kg).toFixed(1)} kg</span> },
            { title: t('未到'), align: 'right', render: (_, l) => (l.order_qty - l.received_qty > 0 ? <b style={{ color: '#d97706' }}>{l.order_qty - l.received_qty} {t('件')}</b> : '—') },
            { title: t('到货金额'), dataIndex: 'received_amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
          ]} />
          <Typography.Title level={5} style={{ marginTop: 16 }}>{t('到货记录')}</Typography.Title>
          <Table<Receipt> size="small" rowKey="batch_no" pagination={false} dataSource={receipts} locale={{ emptyText: t('尚未到货') }} columns={[
            { title: t('入库日'), dataIndex: 'inbound_date' }, { title: t('入库单'), dataIndex: 'inbound_order_no', render: (v) => <span className="mono">{v}</span> },
            { title: t('批次'), dataIndex: 'batch_no', render: (v) => <span className="mono" style={{ fontSize: 14 }}>{v}</span> },
            { title: t('商品'), dataIndex: 'sku_name' }, { title: t('件数'), dataIndex: 'init_qty', align: 'right' },
            { title: t('实重 kg'), dataIndex: 'init_weight_kg', align: 'right', render: (v) => <span className="mono">{Number(v).toFixed(1)}</span> },
            { title: t('中心温度'), dataIndex: 'cargo_center_temp_c', render: (v, r) => <Space size={4}>{Number(v).toFixed(1)}℃{r.temp_override_by && <Tooltip title={t('超温收货，{0} 授权', [r.temp_override_by])}><Tag color="orange" bordered={false}>{t('授权')}</Tag></Tooltip>}</Space> },
          ]} />
        </>}
      </Drawer>
      {editing && <POEditor po={editing} onClose={(no) => { setEditing(null); if (no) { qc.invalidateQueries({ queryKey: ['pos'] }); qc.invalidateQueries({ queryKey: ['po'] }); setSel(no); } }} />}
      <Modal title={t('关闭采购单 {0}', [closing?.po_no ?? ''])} open={!!closing} onCancel={() => setClosing(null)} confirmLoading={act.isPending} okText={t('确认关闭')}
        onOk={async () => { const v = await cform.validateFields().catch(() => null); if (!v) return; act.mutate({ po_no: closing!.po_no, action: 'close', reason: v.reason }); }}>
        <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={t('已到 {0}/{1} 件；关闭后剩余数量不再收货，已到货部分照常结算。', [closing?.received_qty, closing?.order_qty])} />
        <Form form={cform} layout="vertical"><Form.Item name="reason" label={t('关闭原因')} rules={[{ required: true, message: t('请填写原因') }]}><Input.TextArea rows={2} placeholder={t('如：供应商缺货，剩余不再送')} /></Form.Item></Form>
      </Modal>
    </div>
  );
}
