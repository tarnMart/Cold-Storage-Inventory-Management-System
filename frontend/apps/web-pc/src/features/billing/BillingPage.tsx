import { useState } from 'react';
import { Alert, App, Button, Card, Col, DatePicker, Descriptions, Empty, Form, Input, InputNumber, Modal, Progress, Row, Select, Space, Table, Tag, Typography } from 'antd';
import { AuditOutlined, CalculatorOutlined, ClockCircleOutlined, MoneyCollectOutlined, PrinterOutlined, StopOutlined, WalletOutlined } from '@ant-design/icons';
import { D, sum } from '@cold/shared-core';
import { can } from '../../api/client';
import { Kpi } from '../../components/Kpi';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs, { type Dayjs } from 'dayjs';
import { api, newIdemKey, type List } from '../../api/client';
import { useOwners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { esc, printHtml } from '../../lib/printHtml';
import { t, locale, lang } from '../../i18n';

interface Line { kind: string; ref: string; desc: string; basis: string; amount: string }

// 对账单明细的摘要 / 计费依据由后端按中文模板生成（出账后固化），英文界面按片段替换显示
const STMT_EN: [string, string][] = [
  ['超仓临时托位费', 'Overage pallet fee'], ['包仓托位月租', 'Pallet lease (monthly)'], ['包面积月租', 'Area lease (monthly)'], ['最低起租补差', 'Minimum-period top-up'],
  ['入库装卸', 'Inbound handling'], ['出库装卸', 'Outbound handling'], ['缠膜', 'Stretch wrapping'], ['贴标', 'Labeling'], ['速冻', 'Blast freezing'], ['合同月租', 'Contract monthly rent'],
  [' 天 × 日均 ', ' days × avg '], [' 元/吨·天', ' CNY/t·day'], [' 元/托·月', ' CNY/pallet·month'], [' 元/吨', ' CNY/t'], [' 吨 × ', ' t × '], [' 托 × ', ' pallets × '],
  ['已计 ', 'Charged '], [' 天，合同最低 ', ' days, contract minimum '], [' 托，超出部分按日计', ' pallets, excess charged daily'], ['峰值 ', 'Peak '], [' 天', ' days'],
];
const stmtText = (v: string) => (lang === 'en' ? STMT_EN.reduce((a, [zh, en]) => a.split(zh).join(en), v) : v);
interface Statement {
  owner_id: number; owner_name: string; period: string; billing_mode: string; storage_fee: string; min_charge_topup: string; overflow_fee: string;
  handling_fee: string; total_amount: string; lines: Line[]; issued?: { statement_no: string; issued_at: string; status: string };
}
type Hist = { id: number; statement_no: string; owner_id: number; owner_name: string; period: string; total_amount: string; paid_amount: string; outstanding: string; status: string;
  issued_at: string; due_date: string; overdue_days: number; issued_by: string; last_received_on: string | null };
type Receipt = { receipt_no: string; amount: string; method: string; received_on: string; remark: string | null; operator: string };
const METHOD: Record<string, string> = { BANK: t('银行转账'), WECHAT: t('微信'), ALIPAY: t('支付宝'), CASH: t('现金'), OFFSET: t('抵扣') };
const STATUS: Record<string, { label: string; color: string }> = { ISSUED: { label: t('待收款'), color: 'blue' }, PARTIAL: { label: t('部分收款'), color: 'orange' }, PAID: { label: t('已结清'), color: 'green' }, VOID: { label: t('已作废'), color: 'default' } };
const KIND: Record<string, { label: string; color: string }> = {
  STORAGE: { label: t('冷藏费'), color: 'blue' }, MIN_TOPUP: { label: t('起租补差'), color: 'orange' }, OVERFLOW: { label: t('超仓费'), color: 'red' }, HANDLING: { label: t('装卸费'), color: 'green' },
};
const money = (v: string | number) => `¥ ${Number(v).toLocaleString(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;

export function BillingPage() {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const { data: owners } = useOwners(true);
  const tpl = (owners ?? []).filter((o) => !o.is_self_operated);
  const [ownerId, setOwnerId] = useState<number>();
  const [period, setPeriod] = useState<Dayjs>(dayjs().subtract(1, 'month'));
  const [st, setSt] = useState<Statement | null>(null);
  const hist = useQuery({ queryKey: ['statements'], queryFn: () => api.get<List<Hist>>('/api/v1/billing/statements'), select: (d) => d.items });

  const canVoid = can('billing.void'), canRecv = can('billing.receive'), canIssue = can('billing.issue');
  const [recv, setRecv] = useState<Hist | null>(null);
  const [voiding, setVoiding] = useState<Hist | null>(null);
  const [rform] = Form.useForm();
  const [vform] = Form.useForm();
  const cur = (hist.data ?? []).find((h) => h.statement_no === st?.issued?.statement_no && h.status !== 'VOID');
  const receipts = useQuery({ queryKey: ['receipts', cur?.statement_no], enabled: !!cur, queryFn: () => api.get<List<Receipt>>(`/api/v1/billing/receipts?statement_no=${cur!.statement_no}`), select: (d) => d.items });
  const receive = useMutation({
    mutationFn: (b: object) => api.post('/api/v1/billing/statement/receive', b, newIdemKey()),
    onSuccess: () => { message.success(t('收款已登记')); setRecv(null); qc.invalidateQueries({ queryKey: ['statements'] }); qc.invalidateQueries({ queryKey: ['receipts'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const voidM = useMutation({
    mutationFn: (b: object) => api.post('/api/v1/billing/statement/void', b),
    onSuccess: () => { message.success(t('已作废，可重新出账')); setVoiding(null); setSt(null); qc.invalidateQueries({ queryKey: ['statements'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const active = (hist.data ?? []).filter((h) => h.status !== 'VOID');
  const ar = { total: D(sum(active.map((h) => h.total_amount), 2)), paid: D(sum(active.map((h) => h.paid_amount), 2)), open: D(sum(active.map((h) => h.outstanding), 2)),
    overdue: D(sum(active.filter((h) => h.overdue_days > 0 && D(h.outstanding).greaterThan(0)).map((h) => h.outstanding), 2)),
    overdueN: active.filter((h) => h.overdue_days > 0 && D(h.outstanding).greaterThan(0)).length };
  const openRecv = (h: Hist) => { rform.setFieldsValue({ amount: h.outstanding, method: 'BANK', received_on: dayjs(), remark: '' }); setRecv(h); };

  const req = () => ({ owner_id: ownerId, period: period.format('YYYY-MM') });
  const preview = useMutation({ mutationFn: () => api.post<Statement>('/api/v1/billing/statement/preview', req()), onSuccess: setSt, onError: (e: Error) => { message.error(e.message); } });
  const issue = useMutation({
    mutationFn: () => api.post<Statement>('/api/v1/billing/statement/issue', req(), newIdemKey()),
    onSuccess: (s) => { setSt(s); qc.invalidateQueries({ queryKey: ['statements'] }); message.success(t('已出账 {0}', [s.issued?.statement_no])); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const periodOpen = !period.endOf('month').isBefore(dayjs(), 'day');
  const confirmIssue = () => modal.confirm({
    title: t('确认出具 {0} {1} 对账单？', [st?.owner_name, st?.period]), content: t('合计 {0}。出账后明细固化，相关装卸费不再计入其他账单，同一账期不可重复出账。', [money(st!.total_amount)]),
    okText: t('确认出账'), onOk: () => issue.mutateAsync(),
  });
  const print = () => {
    if (!st) return;
    const rows = st.lines.map((l) => `<tr><td>${esc(KIND[l.kind]?.label ?? l.kind)}</td><td>${esc(l.ref)}</td><td>${esc(stmtText(l.desc))}</td><td>${esc(stmtText(l.basis))}</td><td class="num">${esc(Number(l.amount).toFixed(2))}</td></tr>`).join('');
    printHtml(t('对账单 {0} {1}', [st.owner_name, st.period]), `
      <h1>${t('冷库仓储服务月度对账单')}</h1>
      <div class="meta"><span>${t('客户：')}${esc(st.owner_name)}</span><span>${t('账期：')}${esc(st.period)}</span><span>${t('单号：')}${esc(st.issued?.statement_no ?? t('（预览，未出账）'))}</span><span>${t('打印：')}${esc(dayjs().format('YYYY-MM-DD HH:mm'))}</span></div>
      <table><thead><tr><th>${t('费用类型')}</th><th>${t('单据/批次')}</th><th>${t('摘要')}</th><th>${t('计费依据')}</th><th>${t('金额(元)')}</th></tr></thead><tbody>${rows || t('<tr><td colspan="5">本期无费用</td></tr>')}</tbody></table>
      <div class="total">${t('冷藏费')} ${esc(st.storage_fee)} ${t('＋ 起租补差')} ${esc(st.min_charge_topup)} ${t('＋ 超仓费')} ${esc(st.overflow_fee)} ${t('＋ 装卸费')} ${esc(st.handling_fee)} ${t('＝ 合计')} ${esc(Number(st.total_amount).toFixed(2))} ${t('元')}</div>
      <div class="sign"><span>${t('仓储方（盖章）：__________')}</span><span>${t('客户确认（签字盖章）：__________')}</span></div>`);
  };

  return (
    <div className="page">
      <PageHead title={t('3PL 月结对账单')} sub={t('按合同计费：零租按日按吨（日终快照）+ 最低起租补差 / 包托月租 + 超仓 / 装卸增值费；先预览，账期结束后确认出账')} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<AuditOutlined />} color="#1062d6" label={t('累计出账')} value={money(ar.total.toFixed(2))} foot={t('{0} 张有效账单', [active.length])} /></Col>
        <Col span={6}><Kpi icon={<WalletOutlined />} color="#16a34a" label={t('已回款')} value={money(ar.paid.toFixed(2))}
          foot={<Progress percent={ar.total.greaterThan(0) ? Number(ar.paid.div(ar.total).times(100).toFixed(1)) : 0} size="small" style={{ width: 140, margin: 0 }} />} /></Col>
        <Col span={6}><Kpi icon={<MoneyCollectOutlined />} color="#d97706" label={t('应收未收')} value={money(ar.open.toFixed(2))} foot={t('{0} 张待收', [active.filter((h) => D(h.outstanding).greaterThan(0)).length])} /></Col>
        <Col span={6}><Kpi icon={<ClockCircleOutlined />} color={ar.overdueN ? '#dc2626' : '#64748b'} label={t('逾期未收（账期 30 天）')} value={money(ar.overdue.toFixed(2))} foot={t('{0} 张逾期', [ar.overdueN])} /></Col>
      </Row>
      <Card size="small">
        <Space wrap>
          <Select placeholder={t('选择代管货主')} style={{ width: 220 }} value={ownerId} onChange={(v) => { setOwnerId(v); setSt(null); }} options={tpl.map((o) => ({ value: o.id, label: o.owner_name }))} />
          <DatePicker picker="month" value={period} allowClear={false} onChange={(v) => { if (v) { setPeriod(v); setSt(null); } }} disabledDate={(d) => d.isAfter(dayjs(), 'month')} />
          <Button type="primary" icon={<CalculatorOutlined />} disabled={!ownerId} loading={preview.isPending} onClick={() => preview.mutate()}>{t('计算预览')}</Button>
        </Space>
      </Card>

      {st ? (
        <Card size="small" title={<Space>{st.owner_name} · {st.period}{st.issued ? <Tag color="green">{t('已出账')} {st.issued.statement_no}</Tag> : <Tag color="orange">{t('预览')}</Tag>}</Space>}
          extra={<Space>
            <Button icon={<PrinterOutlined />} onClick={print}>{t('打印')}</Button>
            {!st.issued && canIssue && <Button type="primary" icon={<AuditOutlined />} disabled={periodOpen} loading={issue.isPending} onClick={confirmIssue}>{t('确认出账')}</Button>}
          </Space>}>
          {!st.issued && periodOpen && <Alert type="warning" showIcon style={{ marginBottom: 10 }} message={t('账期尚未结束：当前金额为截至今日的预估，月末后方可出账。')} />}
          {st.issued && <Alert type="success" showIcon style={{ marginBottom: 10 }} message={t('出账时间 {0}，以下为出账时固化的明细，不受合同后续调整影响。', [dayjs(st.issued.issued_at).format('YYYY-MM-DD HH:mm')])} />}
          <Descriptions size="small" bordered column={5} style={{ marginBottom: 12 }}>
            <Descriptions.Item label={t('冷藏费')}>{money(st.storage_fee)}</Descriptions.Item>
            <Descriptions.Item label={t('起租补差')}>{money(st.min_charge_topup)}</Descriptions.Item>
            <Descriptions.Item label={t('超仓费')}>{money(st.overflow_fee)}</Descriptions.Item>
            <Descriptions.Item label={t('装卸费')}>{money(st.handling_fee)}</Descriptions.Item>
            <Descriptions.Item label={t('合计')}><Typography.Text strong style={{ fontSize: 16 }}>{money(st.total_amount)}</Typography.Text></Descriptions.Item>
          </Descriptions>
          {cur && (
            <Alert style={{ marginBottom: 12 }} type={cur.status === 'PAID' ? 'success' : cur.overdue_days > 0 ? 'error' : 'info'} showIcon
              message={<Space split="·"><span>{STATUS[cur.status]?.label}</span><span>{t('已收')} {money(cur.paid_amount)} / {money(cur.total_amount)}</span>
                <span>{t('到期日')} {cur.due_date}{cur.overdue_days > 0 && D(cur.outstanding).greaterThan(0) ? t('（已逾期 {0} 天）', [cur.overdue_days]) : ''}</span></Space>}
              action={<Space>
                {canRecv && D(cur.outstanding).greaterThan(0) && <Button size="small" type="primary" icon={<MoneyCollectOutlined />} onClick={() => openRecv(cur)}>{t('登记收款')}</Button>}
                {canVoid && D(cur.paid_amount).isZero() && <Button size="small" danger icon={<StopOutlined />} onClick={() => { vform.resetFields(); setVoiding(cur); }}>{t('作废')}</Button>}
              </Space>}
              description={receipts.data?.length ? <Table<Receipt> size="small" rowKey="receipt_no" pagination={false} dataSource={receipts.data} style={{ marginTop: 6 }} columns={[
                { title: t('收款日'), dataIndex: 'received_on' }, { title: t('方式'), dataIndex: 'method', render: (v) => METHOD[v] ?? v },
                { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> }, { title: t('经办'), dataIndex: 'operator' }, { title: t('备注'), dataIndex: 'remark' },
              ]} /> : undefined} />
          )}
          <Table<Line> size="small" rowKey={(l, i) => `${l.kind}-${l.ref}-${i}`} dataSource={st.lines} pagination={{ pageSize: 15, showSizeChanger: false, showTotal: (tx) => t('共 {0} 条明细', [tx]) }} locale={{ emptyText: t('本期无费用') }} columns={[
            { title: t('类型'), dataIndex: 'kind', width: 100, render: (v) => <Tag color={KIND[v]?.color}>{KIND[v]?.label ?? v}</Tag> },
            { title: t('单据 / 批次'), dataIndex: 'ref', render: (v) => <span className="mono">{v}</span> }, { title: t('摘要'), dataIndex: 'desc', render: (v) => stmtText(v) },
            { title: t('计费依据'), dataIndex: 'basis', render: (v) => <span style={{ color: '#64748b' }}>{stmtText(v)}</span> },
            { title: t('金额'), dataIndex: 'amount', align: 'right', render: (v) => <span className="mono">{Number(v).toFixed(2)}</span> },
          ]} />
        </Card>
      ) : (
        <Card size="small"><Empty description={tpl.length ? t('选择货主与账期后点击"计算预览"') : t('尚无 3PL 代管货主，请先在基础资料中新增')} /></Card>
      )}

      <Card size="small" title={t('已出账单')}>
        <Table<Hist> size="small" rowKey="id" loading={hist.isLoading} dataSource={hist.data} pagination={{ pageSize: 10 }} locale={{ emptyText: t('暂无') }}
          onRow={(h) => ({ style: { cursor: 'pointer' }, onClick: () => { setOwnerId(h.owner_id); setPeriod(dayjs(h.period + '-01')); api.post<Statement>('/api/v1/billing/statement/preview', { owner_id: h.owner_id, period: h.period }).then(setSt); } })}
          columns={[
            { title: t('单号'), dataIndex: 'statement_no', render: (v) => <span className="mono">{v}</span> }, { title: t('货主'), dataIndex: 'owner_name' }, { title: t('账期'), dataIndex: 'period', render: (v) => <span className="mono">{v}</span> },
            { title: t('合计'), dataIndex: 'total_amount', align: 'right', render: (v) => <b className="mono">{money(v)}</b> },
            { title: t('回款'), width: 170, render: (_, h) => h.status === 'VOID' ? '-' : <Progress size="small" style={{ margin: 0 }} percent={D(h.total_amount).greaterThan(0) ? Number(D(h.paid_amount).div(h.total_amount).times(100).toFixed(0)) : 100}
                status={h.status === 'PAID' ? 'success' : h.overdue_days > 0 ? 'exception' : 'normal'} /> },
            { title: t('未收'), dataIndex: 'outstanding', align: 'right', render: (v, h) => h.status === 'VOID' ? '-' : <span className="mono" style={{ color: D(v).greaterThan(0) ? '#d97706' : '#94a3b8' }}>{money(v)}</span> },
            { title: t('状态'), dataIndex: 'status', render: (v, h) => <Space size={4}><Tag color={STATUS[v]?.color}>{STATUS[v]?.label ?? v}</Tag>
                {h.overdue_days > 0 && D(h.outstanding).greaterThan(0) && v !== 'VOID' && <Tag color="red" bordered={false}>{t('逾期')} {h.overdue_days} {t('天')}</Tag>}</Space> },
            { title: t('到期日'), dataIndex: 'due_date', render: (v) => <span className="mono">{v}</span> }, { title: t('出账时间'), dataIndex: 'issued_at', render: (v) => <span className="mono">{dayjs(v).format('YYYY-MM-DD')}</span> },
            { title: '', width: 90, render: (_, h) => canRecv && h.status !== 'VOID' && D(h.outstanding).greaterThan(0)
                ? <Button size="small" type="link" icon={<MoneyCollectOutlined />} onClick={(e) => { e.stopPropagation(); openRecv(h); }}>{t('收款')}</Button> : null },
          ]} />
      </Card>
      <Modal title={t('登记收款 · {0} {1}', [recv?.owner_name ?? '', recv?.period ?? ''])} open={!!recv} onCancel={() => setRecv(null)} confirmLoading={receive.isPending} destroyOnClose
        onOk={async () => { const v = await rform.validateFields().catch(() => null); if (!v) return; receive.mutate({ statement_no: recv!.statement_no, amount: String(v.amount), method: v.method, received_on: v.received_on.format('YYYY-MM-DD'), remark: v.remark ?? '' }); }}>
        {recv && <Descriptions size="small" column={3} bordered style={{ marginBottom: 12 }}>
          <Descriptions.Item label={t('应收')}>{money(recv.total_amount)}</Descriptions.Item><Descriptions.Item label={t('已收')}>{money(recv.paid_amount)}</Descriptions.Item>
          <Descriptions.Item label={t('未收')}><b style={{ color: '#d97706' }}>{money(recv.outstanding)}</b></Descriptions.Item></Descriptions>}
        <Form form={rform} layout="vertical">
          <Row gutter={12}>
            <Col span={12}><Form.Item name="amount" label={t('本次收款 元')} rules={[{ required: true }, { validator: (_, v) => (D(v ?? 0).greaterThan(0) && recv && !D(v).greaterThan(recv.outstanding)
              ? Promise.resolve() : Promise.reject(new Error(t('须大于 0 且不超过未收 {0}', [recv?.outstanding])))) }]}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
            <Col span={12}><Form.Item name="method" label={t('收款方式')} rules={[{ required: true }]}><Select options={Object.entries(METHOD).map(([value, label]) => ({ value, label }))} /></Form.Item></Col>
            <Col span={12}><Form.Item name="received_on" label={t('到账日期')} rules={[{ required: true }]}><DatePicker style={{ width: '100%' }} disabledDate={(d) => d.isAfter(dayjs())} /></Form.Item></Col>
            <Col span={12}><Form.Item name="remark" label={t('备注')}><Input placeholder={t('如：银行流水号后 6 位')} /></Form.Item></Col>
          </Row>
        </Form>
      </Modal>
      <Modal title={t('作废对账单')} open={!!voiding} onCancel={() => setVoiding(null)} okText={t('确认作废')} okButtonProps={{ danger: true }} confirmLoading={voidM.isPending} destroyOnClose
        onOk={async () => { const v = await vform.validateFields().catch(() => null); if (!v) return; voidM.mutate({ statement_no: voiding!.statement_no, reason: v.reason }); }}>
        <Alert type="warning" showIcon style={{ marginBottom: 12 }} message={t('作废后该账期装卸费将解绑，可按当前合同重新出账；已收款账单不可作废。')} />
        <Form form={vform} layout="vertical"><Form.Item name="reason" label={t('作废原因')} rules={[{ required: true, message: t('请填写原因') }]}><Input.TextArea rows={2} /></Form.Item></Form>
      </Modal>
      <Row><Col span={24}><Typography.Text type="secondary" style={{ fontSize: 14 }}>{t('口径：最低起租天数在批次出清当月一次性补差，补差基数为该批次历史日均已计提冷藏费（当天进出按初始吨位 × 单价）。')}</Typography.Text></Col></Row>
    </div>
  );
}
