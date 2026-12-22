import { useMemo, useState } from 'react';
import { Alert, App, Button, Card, Checkbox, Col, DatePicker, Descriptions, Drawer, Empty, Form, Input, InputNumber, Modal, Progress, Row, Segmented, Select, Space, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { AccountBookOutlined, AlertOutlined, DollarOutlined, PrinterOutlined, StopOutlined, WalletOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs, { type Dayjs } from 'dayjs';
import { D } from '@cold/shared-core';
import { api, can, newIdemKey, type List } from '../../api/client';
import { useOwners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { EChart } from '../../components/EChart';
import { esc, printHtml } from '../../lib/printHtml';
import './ledger.css';
import { t, locale } from '../../i18n';

type Dir = 'AR' | 'AP';
interface LedgerRow {
  partner_id: number; partner_code: string; partner_name: string; payment_days: number; credit_limit: string; contact_name: string | null; contact_phone: string | null;
  open_amount: string; not_due: string; od_1_30: string; od_31_60: string; od_61_90: string; od_90: string; overdue: string; max_overdue_days: number; open_bills: number;
  unapplied: string; last_paid: string | null; billed: string; settled: string; last_bill: string | null;
}
interface Bill { bill_no: string; partner_name: string; source_type: string; source_no: string; order_no: string | null; bill_date: string; due_date: string;
  amount: string; paid_amount: string; open_amount: string; status: string; overdue_days: number }
interface Payment { payment_no: string; partner_name: string; amount: string; unapplied: string; method: string; paid_on: string; remark: string | null; status: string;
  void_reason: string | null; operator: string | null; allocations: string | null }
interface Statement { opening: string; closing: string; debit: string; credit: string; rows: { date: string; kind: string; no: string; ref: string; debit: string; credit: string; balance: string }[] }

const T = { AR: { bill: t('应收'), pay: t('收款'), who: t('客户'), verb: t('收'), prepaid: t('预收') }, AP: { bill: t('应付'), pay: t('付款'), who: t('供应商'), verb: t('付'), prepaid: t('预付') } };
const METHODS: Record<string, string> = { BANK: t('银行转账'), WECHAT: t('微信'), ALIPAY: t('支付宝'), CASH: t('现金'), OFFSET: t('往来抵扣') };
// 退货冲抵随退货单自动生成，不出现在手工登记的方式里
const METHOD_LABEL: Record<string, string> = { ...METHODS, RETURN: t('退货冲抵') };
const BILL_STATUS: Record<string, { label: string; color: string }> = { OPEN: { label: t('未结'), color: 'orange' }, PARTIAL: { label: t('部分核销'), color: 'blue' }, PAID: { label: t('已结清'), color: 'green' } };
const AGING = [
  { key: 'not_due', label: t('未到期'), color: '#94a3b8' }, { key: 'od_1_30', label: t('逾期 1-30 天'), color: '#f59e0b' },
  { key: 'od_31_60', label: t('31-60 天'), color: '#f97316' }, { key: 'od_61_90', label: t('61-90 天'), color: '#ef4444' }, { key: 'od_90', label: t('90 天以上'), color: '#991b1b' },
] as const;
const money = (v: string | number, d = 2) => `¥${Number(v).toLocaleString(locale, { minimumFractionDigits: d, maximumFractionDigits: d })}`;

function PayModal({ dir, partner, bills, onClose }: { dir: Dir; partner: LedgerRow; bills: Bill[]; onClose: () => void }) {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [form] = Form.useForm();
  const owner = useOwners().data?.find((o) => o.is_self_operated);
  const open = bills.filter((b) => b.status !== 'PAID');
  const [pick, setPick] = useState<string[]>([]);
  const picked = open.filter((b) => pick.includes(b.bill_no));
  const pickedSum = picked.reduce((a, b) => a.plus(b.open_amount), D(0));
  const amount: string | undefined = Form.useWatch('amount', form);
  const tx = T[dir];
  const key = useMemo(() => newIdemKey(), []);
  const save = useMutation({
    mutationFn: (b: object) => api.post<{ payment_no: string; applied: string; unapplied: string }>('/api/v1/partner/payments', b, key),
    onSuccess: (r) => {
      message.success(t('已登记{0} {1}：核销 {2}{3}', [tx.pay, r.payment_no, money(r.applied), Number(r.unapplied) > 0 ? t('，余 {0} 记为{1}', [money(r.unapplied), tx.prepaid]) : '']));
      qc.invalidateQueries({ queryKey: ['ledger'] }); onClose();
    },
    onError: (e: Error) => { message.error(e.message); },
  });
  const submit = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    if (!owner) return void message.error(t('没有自营货主'));
    // 指定单据时按到期日先后把金额分给勾选的单据，多出的部分由服务端继续按到期日自动核销
    let left = D(v.amount);
    const allocations = picked.map((b) => { const a = left.lessThan(b.open_amount) ? left : D(b.open_amount); left = left.minus(a); return { bill_no: b.bill_no, amount: a.toFixed(2) }; }).filter((a) => D(a.amount).greaterThan(0));
    save.mutate({ direction: dir, partner_id: partner.partner_id, owner_id: owner.id, amount: String(v.amount), method: v.method, paid_on: (v.paid_on as Dayjs).format('YYYY-MM-DD'), remark: v.remark ?? '', allocations });
  };
  const over = amount ? D(amount).minus(pick.length ? pickedSum : partner.open_amount) : D(0);
  return (
    <Modal title={t('登记{0} · {1}', [tx.pay, partner.partner_name])} open onCancel={onClose} onOk={submit} confirmLoading={save.isPending} okText={t('确认{0}', [tx.pay])} width={760} destroyOnClose>
      <Descriptions size="small" column={3} style={{ marginBottom: 12 }}>
        <Descriptions.Item label={t('未结{0}', [tx.bill])}><b>{money(partner.open_amount)}</b></Descriptions.Item>
        <Descriptions.Item label={t('其中逾期')}><span style={{ color: Number(partner.overdue) > 0 ? '#dc2626' : undefined }}>{money(partner.overdue)}</span></Descriptions.Item>
        <Descriptions.Item label={t('{0}余额', [tx.prepaid])}>{money(partner.unapplied)}</Descriptions.Item>
      </Descriptions>
      <Form form={form} layout="vertical" initialValues={{ method: 'BANK', paid_on: dayjs() }}>
        <Row gutter={12}>
          <Col span={7}><Form.Item name="amount" label={t('{0}金额（元）', [tx.pay])} rules={[{ required: true, message: t('请输入金额') }]}
            extra={over.greaterThan(0) ? <span style={{ color: '#d97706' }}>{t('超出')} {money(over.toFixed(2))}{t('，')}{pick.length ? t('先按到期日冲其他未结单据，仍有余额') : ''}{t('记为')}{tx.prepaid}</span> : undefined}>
            <InputNumber<string> min="0.01" stringMode precision={2} style={{ width: '100%' }} /></Form.Item></Col>
          <Col span={5}><Form.Item name="method" label={t('方式')}><Select options={Object.entries(METHODS).map(([value, label]) => ({ value, label }))} /></Form.Item></Col>
          <Col span={5}><Form.Item name="paid_on" label={t('日期')} rules={[{ required: true }]}><DatePicker style={{ width: '100%' }} disabledDate={(d) => d.isAfter(dayjs(), 'day')} /></Form.Item></Col>
          <Col span={7}><Form.Item name="remark" label={t('备注 / 流水号')}><Input /></Form.Item></Col>
        </Row>
      </Form>
      <Space style={{ marginBottom: 6 }}>
        <Typography.Text strong>{t('核销单据')}</Typography.Text>
        <Typography.Text type="secondary" style={{ fontSize: 14 }}>{t('不勾选则按到期日先后自动核销；勾选后先冲勾选的单据')}</Typography.Text>
        {pick.length > 0 && <Button size="small" type="link" onClick={() => form.setFieldValue('amount', pickedSum.toFixed(2))}>{t('金额 = 勾选合计')} {money(pickedSum.toFixed(2))}</Button>}
      </Space>
      <Table<Bill> size="small" rowKey="bill_no" pagination={false} scroll={{ y: 260 }} dataSource={open}
        rowSelection={{ selectedRowKeys: pick, onChange: (k) => setPick(k as string[]) }} locale={{ emptyText: t('没有未结{0}单据', [tx.bill]) }} columns={[
          { title: t('单据'), dataIndex: 'bill_no', render: (v, b) => <span className="mono" style={{ fontSize: 14 }}>{v}<br /><span style={{ color: '#94a3b8' }}>{b.order_no}</span></span> },
          { title: t('日期 / 到期'), render: (_, b) => <span className="mono" style={{ fontSize: 14 }}>{b.bill_date} → {b.due_date}</span> },
          { title: t('逾期'), dataIndex: 'overdue_days', render: (v) => (v > 0 ? <Tag color={v > 30 ? 'red' : 'orange'} bordered={false}>{v} {t('天')}</Tag> : '—') },
          { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v) => money(v) },
          { title: t('未结'), dataIndex: 'open_amount', align: 'right', render: (v) => <b>{money(v)}</b> },
        ]} />
    </Modal>
  );
}

function PartnerDrawer({ dir, row, onClose, onPay }: { dir: Dir; row: LedgerRow; onClose: () => void; onPay: (bills: Bill[]) => void }) {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const tx = T[dir];
  const [onlyOpen, setOnlyOpen] = useState(true);
  const bills = useQuery({ queryKey: ['ledger', 'bills', dir, row.partner_id], queryFn: () => api.get<List<Bill>>(`/api/v1/partner/bills?direction=${dir}&partner_id=${row.partner_id}`), select: (d) => d.items });
  const pays = useQuery({ queryKey: ['ledger', 'pays', dir, row.partner_id], queryFn: () => api.get<List<Payment>>(`/api/v1/partner/payments?direction=${dir}&partner_id=${row.partner_id}`), select: (d) => d.items });
  const [range, setRange] = useState<[Dayjs, Dayjs]>([dayjs().startOf('month'), dayjs()]);
  const stmt = useQuery({ queryKey: ['ledger', 'stmt', dir, row.partner_id, range[0].format('YYYYMMDD'), range[1].format('YYYYMMDD')],
    queryFn: () => api.get<Statement>(`/api/v1/partner/statement?direction=${dir}&partner_id=${row.partner_id}&from=${range[0].format('YYYY-MM-DD')}&to=${range[1].format('YYYY-MM-DD')}`) });
  const credit = useQuery({ queryKey: ['ledger', 'credit', row.partner_id], enabled: dir === 'AR' && Number(row.credit_limit) > 0,
    queryFn: () => api.get<{ credit_limit: string; used: string; available: string; open_orders: string; ar_open: string; prepaid: string }>(`/api/v1/partner/credit?customer_id=${row.partner_id}`) });
  const voidPay = useMutation({
    mutationFn: (b: { payment_no: string; reason: string }) => api.post('/api/v1/partner/payments/void', b),
    onSuccess: () => { message.success(t('已作废，相关{0}单据已恢复未结', [tx.bill])); qc.invalidateQueries({ queryKey: ['ledger'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const askVoid = (p: Payment) => {
    let reason = '';
    modal.confirm({ title: t('作废{0} {1}？', [tx.pay, p.payment_no]), okButtonProps: { danger: true }, okText: t('作废'),
      content: <><Alert type="warning" showIcon style={{ margin: '8px 0' }} message={t('将撤销其 {0} 的全部核销，被冲单据恢复未结。', [money(p.amount)])} />
        <Input.TextArea rows={2} placeholder={t('作废原因（必填），如：银行退票')} onChange={(e) => { reason = e.target.value; }} /></>,
      onOk: () => (reason.trim() ? voidPay.mutateAsync({ payment_no: p.payment_no, reason }) : (message.error(t('请填写作废原因')), Promise.reject())) });
  };
  const print = () => {
    const s = stmt.data;
    if (!s) return;
    printHtml(t('{0}对账单 {1}', [tx.who, row.partner_name]), `<h2>${tx.who}${t('往来对账单')}</h2>
      <div class="meta"><span>${tx.who}${t('：')}${esc(row.partner_name)}${t('（')}${esc(row.partner_code)}${t('）')}</span><span>${t('期间：')}${range[0].format('YYYY-MM-DD')} ${t('至')} ${range[1].format('YYYY-MM-DD')}</span><span>${t('账期：')}${row.payment_days} ${t('天')}</span></div>
      <table><thead><tr><th>${t('日期')}</th><th>${t('摘要')}</th><th>${t('单号')}</th><th>${t('关联')}</th><th>${tx.bill}${t('增加')}</th><th>${tx.pay}</th><th>${t('余额')}</th></tr></thead><tbody>
      <tr><td></td><td>${t('期初余额')}</td><td></td><td></td><td></td><td></td><td class="r">${D(s.opening).toFixed(2)}</td></tr>
      ${s.rows.map((r) => `<tr><td>${esc(r.date)}</td><td>${r.kind === 'BILL' ? (dir === 'AR' ? t('销售出库') : t('采购收货')) : r.ref.startsWith('RETURN') ? t('退货冲减') : tx.pay}</td><td>${esc(r.no)}</td><td>${esc(r.ref)}</td>
        <td class="r">${Number(r.debit) ? D(r.debit).toFixed(2) : ''}</td><td class="r">${Number(r.credit) ? D(r.credit).toFixed(2) : ''}</td><td class="r">${D(r.balance).toFixed(2)}</td></tr>`).join('')}
      </tbody><tfoot><tr><td colspan="4">${t('本期合计 / 期末余额')}</td><td class="r">${D(s.debit).toFixed(2)}</td><td class="r">${D(s.credit).toFixed(2)}</td><td class="r">${D(s.closing).toFixed(2)}</td></tr></tfoot></table>
      <div class="meta"><span>${t('余额为正表示')}${dir === 'AR' ? t('贵方尚欠我方') : t('我方尚欠贵方')}${t('货款。请核对，如有异议请于 7 日内反馈。')}</span></div>
      <div class="meta"><span>${t('我方（盖章）：')}</span><span>${tx.who}${t('确认（盖章）：')}</span></div>`);
  };
  const canPay = can(dir === 'AR' ? 'partner_ar.receive' : 'partner_ap.pay'), canVoid = can('partner_fin.void');
  const billRows = (bills.data ?? []).filter((b) => !onlyOpen || b.status !== 'PAID');
  return (
    <Drawer width={900} open onClose={onClose} mask={false} rootClassName="ledger-drawer" title={<Space>{row.partner_name}<Tag>{row.partner_code}</Tag><span style={{ fontWeight: 400, color: '#64748b', fontSize: 14 }}>{t('账期')} {row.payment_days} {t('天')}</span></Space>}
      extra={canPay && <Button type="primary" icon={<WalletOutlined />} onClick={() => onPay(bills.data ?? [])}>{t('登记')}{tx.pay}</Button>}>
      <Row gutter={12} style={{ marginBottom: 12 }}>
        <Col span={6}><Card size="small"><div className="muted">{t('未结')}{tx.bill}</div><div style={{ fontSize: 20, fontWeight: 600 }}>{money(row.open_amount, 0)}</div><div className="muted" style={{ fontSize: 14 }}>{row.open_bills} {t('张单据')}</div></Card></Col>
        <Col span={6}><Card size="small"><div className="muted">{t('其中逾期')}</div><div style={{ fontSize: 20, fontWeight: 600, color: Number(row.overdue) > 0 ? '#dc2626' : undefined }}>{money(row.overdue, 0)}</div><div className="muted" style={{ fontSize: 14 }}>{t('最长')} {row.max_overdue_days > 0 ? row.max_overdue_days : 0} {t('天')}</div></Card></Col>
        <Col span={6}><Card size="small"><div className="muted">{tx.prepaid}{t('余额')}</div><div style={{ fontSize: 20, fontWeight: 600 }}>{money(row.unapplied, 0)}</div><div className="muted" style={{ fontSize: 14 }}>{t('最近')}{tx.pay} {row.last_paid ?? '—'}</div></Card></Col>
        <Col span={6}><Card size="small"><div className="muted">{t('信用额度')}</div>{credit.data ? <>
          <div style={{ fontSize: 20, fontWeight: 600 }}>{money(credit.data.credit_limit, 0)}</div>
          <Tooltip title={t('占用 = 未收 {0} − {1} {2} + 在途订单 {3}', [money(credit.data.ar_open, 0), tx.prepaid, money(credit.data.prepaid, 0), money(credit.data.open_orders, 0)])}>
            <Progress size="small" style={{ margin: 0 }} percent={Math.min(100, Math.round((Number(credit.data.used) / Number(credit.data.credit_limit)) * 100))} status={Number(credit.data.available) < 0 ? 'exception' : 'normal'}
              format={() => (Number(credit.data!.available) < 0 ? t('超额') : t('余 {0} 万', [Math.round(Number(credit.data!.available) / 10000)]))} /></Tooltip></>
          : <div style={{ fontSize: 20, color: '#94a3b8' }}>{dir === 'AR' ? t('不控制') : '—'}</div>}</Card></Col>
      </Row>
      <Tabs items={[
        { key: 'bills', label: t('{0}单据', [tx.bill]), children: <>
          <Checkbox checked={onlyOpen} onChange={(e) => setOnlyOpen(e.target.checked)} style={{ marginBottom: 8 }}>{t('只看未结')}</Checkbox>
          <Table<Bill> size="small" rowKey="bill_no" loading={bills.isLoading} dataSource={billRows} pagination={{ pageSize: 12, showSizeChanger: false }} columns={[
            { title: t('单据'), dataIndex: 'bill_no', render: (v) => <span className="mono" style={{ fontSize: 14 }}>{v}</span> },
            { title: dir === 'AR' ? t('销售单 / 出库单') : t('采购单 / 批次'), render: (_, b) => <span className="mono" style={{ fontSize: 14 }}>{b.order_no ?? '-'}<br /><span style={{ color: '#94a3b8' }}>{b.source_no}</span></span> },
            { title: t('日期'), dataIndex: 'bill_date' }, { title: t('到期'), dataIndex: 'due_date', render: (v, b) => <Space size={4}>{v}{b.status !== 'PAID' && b.overdue_days > 0 && <Tag color={b.overdue_days > 30 ? 'red' : 'orange'} bordered={false}>{t('逾期')} {b.overdue_days} {t('天')}</Tag>}</Space> },
            { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
            { title: t('已核销'), dataIndex: 'paid_amount', align: 'right', render: (v) => <span className="mono">{money(v)}</span> },
            { title: t('未结'), dataIndex: 'open_amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> },
            { title: t('状态'), dataIndex: 'status', render: (v) => <Tag color={BILL_STATUS[v]?.color}>{BILL_STATUS[v]?.label}</Tag> },
          ]} /></> },
        { key: 'pays', label: t('{0}记录', [tx.pay]), children:
          <Table<Payment> size="small" rowKey="payment_no" loading={pays.isLoading} dataSource={pays.data} pagination={{ pageSize: 12, showSizeChanger: false }} locale={{ emptyText: t('暂无{0}', [tx.pay]) }}
            rowClassName={(p) => (p.status === 'VOID' ? 'row-void' : '')} columns={[
            { title: t('单号'), dataIndex: 'payment_no', render: (v) => <span className="mono" style={{ fontSize: 14 }}>{v}</span> },
            { title: t('日期'), dataIndex: 'paid_on' }, { title: t('方式'), dataIndex: 'method', render: (v) => (v === 'RETURN' ? <Tag color="geekblue" bordered={false}>{t('退货冲抵')}</Tag> : METHOD_LABEL[v] ?? v) },
            { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v, p) => <span className="mono" style={{ textDecoration: p.status === 'VOID' ? 'line-through' : undefined }}>{money(v)}</span> },
            { title: t('核销'), dataIndex: 'allocations', render: (v: string | null, p) => (p.status === 'VOID' ? <Tag>{t('已作废：')}{p.void_reason}</Tag> : v
              ? <Tooltip title={<div className="mono" style={{ fontSize: 14 }}>{v.split(',').map((x) => <div key={x}>{x.replace(':', '  ¥')}</div>)}</div>}><span>{v.split(',').length} {t('张单据')}</span></Tooltip> : '—') },
            { title: t('{0}余额', [tx.prepaid]), dataIndex: 'unapplied', align: 'right', render: (v) => (Number(v) > 0 ? <Tag color="purple" bordered={false}>{money(v)}</Tag> : '—') },
            { title: t('备注'), dataIndex: 'remark' }, { title: t('经办'), dataIndex: 'operator' },
            ...(canVoid ? [{ title: '', width: 50, render: (_: unknown, p: Payment) => p.status === 'NORMAL' && p.method !== 'RETURN' && <Button size="small" type="text" danger icon={<StopOutlined />} onClick={() => askVoid(p)} /> }] : []),
          ]} /> },
        { key: 'stmt', label: t('对账单'), children: <>
          <Space style={{ marginBottom: 8 }}><DatePicker.RangePicker value={range} allowClear={false} onChange={(v) => v?.[0] && v[1] && setRange([v[0], v[1]])}
            presets={[{ label: t('本月'), value: [dayjs().startOf('month'), dayjs()] }, { label: t('上月'), value: [dayjs().subtract(1, 'month').startOf('month'), dayjs().subtract(1, 'month').endOf('month')] }, { label: t('近 90 天'), value: [dayjs().subtract(90, 'day'), dayjs()] }]} />
            <Button icon={<PrinterOutlined />} onClick={print} disabled={!stmt.data}>{t('打印对账单')}</Button></Space>
          {stmt.data && <Table size="small" rowKey={(r) => r.no} pagination={false} scroll={{ y: 360 }} dataSource={stmt.data.rows}
            title={() => <span>{t('期初余额')} <b className="mono">{money(stmt.data!.opening)}</b></span>}
            footer={() => <Space size={24}><span>{t('本期')}{tx.bill} <b className="mono">{money(stmt.data!.debit)}</b></span><span>{t('本期')}{tx.pay} <b className="mono">{money(stmt.data!.credit)}</b></span><span>{t('期末余额')} <b className="mono" style={{ fontSize: 15 }}>{money(stmt.data!.closing)}</b></span></Space>}
            columns={[{ title: t('日期'), dataIndex: 'date', width: 100 }, { title: t('摘要'), dataIndex: 'kind', width: 90, render: (v, r) => (v === 'BILL' ? <Tag color="orange" bordered={false}>{dir === 'AR' ? t('销售出库') : t('采购收货')}</Tag> : r.ref.startsWith('RETURN') ? <Tag color="geekblue" bordered={false}>{t('退货冲减')}</Tag> : <Tag color="green" bordered={false}>{tx.pay}</Tag>) },
              { title: t('单号'), dataIndex: 'no', render: (v) => <span className="mono" style={{ fontSize: 14 }}>{v}</span> }, { title: t('关联'), dataIndex: 'ref', render: (v) => <span className="mono" style={{ fontSize: 14, color: '#64748b' }}>{v}</span> },
              { title: t('{0}增加', [tx.bill]), dataIndex: 'debit', align: 'right', render: (v) => (Number(v) ? money(v) : '') }, { title: tx.pay, dataIndex: 'credit', align: 'right', render: (v) => (Number(v) ? money(v) : '') },
              { title: t('余额'), dataIndex: 'balance', align: 'right', render: (v) => <b className="mono">{money(v)}</b> }]} />}
        </> },
      ]} />
    </Drawer>
  );
}

export function PartnerLedgerPage() {
  const dirs = (['AR', 'AP'] as Dir[]).filter((d) => can(d === 'AR' ? 'partner_ar.view' : 'partner_ap.view'));
  const [dir, setDir] = useState<Dir>(dirs[0] ?? 'AR');
  const tx = T[dir];
  const ledger = useQuery({ queryKey: ['ledger', 'sum', dir], queryFn: () => api.get<List<LedgerRow>>(`/api/v1/partner/ledger?direction=${dir}`), select: (d) => d.items });
  const pays = useQuery({ queryKey: ['ledger', 'pays', dir, 0], queryFn: () => api.get<List<Payment>>(`/api/v1/partner/payments?direction=${dir}`), select: (d) => d.items });
  const [sel, setSel] = useState<LedgerRow | null>(null);
  const [paying, setPaying] = useState<{ row: LedgerRow; bills: Bill[] } | null>(null);
  const [kw, setKw] = useState('');
  const rows = (ledger.data ?? []).filter((r) => !kw || `${r.partner_code}${r.partner_name}`.includes(kw));
  const sum = (k: keyof LedgerRow) => (ledger.data ?? []).reduce((a, r) => a.plus(r[k] as string), D(0));
  const monthPaid = (pays.data ?? []).filter((p) => p.status === 'NORMAL' && dayjs(p.paid_on).isSame(dayjs(), 'month')).reduce((a, p) => a.plus(p.amount), D(0));
  const top = (ledger.data ?? []).filter((r) => Number(r.open_amount) > 0).slice(0, 8).reverse();
  const current = sel && (ledger.data ?? []).find((r) => r.partner_id === sel.partner_id);
  return (
    <div className="page">
      <PageHead title={t('往来账款')} sub={t('自营{0}，按账期计算到期日；{1}默认按到期日先后核销，多出部分记{2}并自动冲抵后续单据', [dir === 'AR' ? t('销售出库自动生成客户应收') : t('采购收货自动生成供应商应付'), tx.pay, tx.prepaid])}
        extra={dirs.length > 1 && <Segmented value={dir} onChange={(v) => { setDir(v as Dir); setSel(null); }} options={[{ label: t('客户应收'), value: 'AR' }, { label: t('供应商应付'), value: 'AP' }]} />} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<AccountBookOutlined />} color="#1062d6" label={t('未结{0}', [tx.bill])} value={money(sum('open_amount').toFixed(0), 0)} foot={t('{0} 家{1}', [(ledger.data ?? []).filter((r) => Number(r.open_amount) > 0).length, tx.who])} /></Col>
        <Col span={6}><Kpi icon={<AlertOutlined />} color={sum('overdue').greaterThan(0) ? '#dc2626' : '#64748b'} label={t('已逾期')} value={money(sum('overdue').toFixed(0), 0)}
          foot={sum('open_amount').greaterThan(0) ? t('占未结 {0}%', [sum('overdue').div(sum('open_amount')).times(100).toFixed(1)]) : undefined} /></Col>
        <Col span={6}><Kpi icon={<DollarOutlined />} color="#16a34a" label={t('本月{0}', [tx.pay])} value={money(monthPaid.toFixed(0), 0)} /></Col>
        <Col span={6}><Kpi icon={<WalletOutlined />} color="#7c3aed" label={t('{0}余额', [tx.prepaid])} value={money(sum('unapplied').toFixed(0), 0)} foot={t('后续单据自动冲抵')} /></Col>
      </Row>
      <Card size="small" title={t('账龄分布（前 8 家{0}）', [tx.who])}>
        {top.length ? <EChart height={Math.max(160, top.length * 34 + 50)} option={{
          tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v: number) => money(v, 0) },
          legend: { top: 0, data: AGING.map((a) => a.label) }, grid: { left: 8, right: 24, top: 32, bottom: 4, containLabel: true },
          xAxis: { type: 'value', axisLabel: { color: '#64748b', formatter: (v: number) => (v ? t('{0}万', [v / 10000]) : '0') }, splitLine: { lineStyle: { color: '#eef2f7' } } },
          yAxis: { type: 'category', data: top.map((r) => r.partner_name), axisTick: { show: false }, axisLine: { show: false }, axisLabel: { color: '#475569' } },
          series: AGING.map((a) => ({ name: a.label, type: 'bar', stack: 'x', itemStyle: { color: a.color }, data: top.map((r) => Number(r[a.key])) })),
        }} /> : <Empty description={t('没有未结{0}', [tx.bill])} />}
      </Card>
      <Card size="small" title={t('{0}{1}余额', [tx.who, tx.bill])} extra={<Input.Search allowClear placeholder={t('编码 / 名称')} style={{ width: 200 }} onChange={(e) => setKw(e.target.value)} />}>
        <Table<LedgerRow> size="small" rowKey="partner_id" loading={ledger.isLoading} dataSource={rows} pagination={false}
          onRow={(r) => ({ onClick: () => setSel(r), style: { cursor: 'pointer' } })} rowClassName={(r) => (r.partner_id === sel?.partner_id ? 'ant-table-row-selected' : '')}
          summary={() => rows.length > 1 ? <Table.Summary.Row><Table.Summary.Cell index={0} colSpan={2}><b>{t('合计')}</b></Table.Summary.Cell>
            <Table.Summary.Cell index={2} align="right"><b className="mono">{money(sum('open_amount').toFixed(2))}</b></Table.Summary.Cell>
            {AGING.map((a, i) => <Table.Summary.Cell key={a.key} index={3 + i} align="right"><span className="mono">{money(sum(a.key).toFixed(0), 0)}</span></Table.Summary.Cell>)}
            <Table.Summary.Cell index={8} align="right"><span className="mono">{money(sum('unapplied').toFixed(0), 0)}</span></Table.Summary.Cell><Table.Summary.Cell index={9} colSpan={2} /></Table.Summary.Row> : null}
          columns={[
            { title: tx.who, render: (_, r) => <span>{r.partner_name}<span className="mono" style={{ color: '#94a3b8', marginLeft: 6, fontSize: 14 }}>{r.partner_code}</span></span> },
            { title: t('账期'), dataIndex: 'payment_days', width: 70, render: (v) => t('{0} 天', [v]) },
            { title: t('未结{0}', [tx.bill]), dataIndex: 'open_amount', align: 'right', sorter: (a, b) => Number(a.open_amount) - Number(b.open_amount), render: (v) => <b className="mono">{money(v)}</b> },
            ...AGING.map((a) => ({ title: <span style={{ color: a.color }}>{a.label}</span>, dataIndex: a.key, align: 'right' as const,
              render: (v: string) => (Number(v) > 0 ? <span className="mono" style={{ color: a.key === 'not_due' ? undefined : a.color }}>{money(v, 0)}</span> : <span style={{ color: '#cbd5e1' }}>—</span>) })),
            { title: tx.prepaid, dataIndex: 'unapplied', align: 'right', render: (v) => (Number(v) > 0 ? <Tag color="purple" bordered={false}>{money(v, 0)}</Tag> : <span style={{ color: '#cbd5e1' }}>—</span>) },
            ...(dir === 'AR' ? [{ title: t('信用额度'), dataIndex: 'credit_limit', align: 'right' as const, render: (v: string) => (Number(v) > 0 ? <span className="mono">{money(v, 0)}</span> : <span style={{ color: '#94a3b8' }}>{t('不控制')}</span>) }] : []),
            { title: t('最近{0}', [tx.pay]), dataIndex: 'last_paid', render: (v) => v ?? '—' },
          ]} />
      </Card>
      {current && <PartnerDrawer dir={dir} row={current} onClose={() => setSel(null)} onPay={(bills) => setPaying({ row: current, bills })} />}
      {paying && <PayModal dir={dir} partner={paying.row} bills={paying.bills} onClose={() => setPaying(null)} />}
    </div>
  );
}
