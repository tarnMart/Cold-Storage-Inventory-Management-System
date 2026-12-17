import { useState } from 'react';
import { Alert, App, Button, Card, Col, DatePicker, Descriptions, Empty, Row, Select, Space, Table, Tag, Typography } from 'antd';
import { AuditOutlined, CalculatorOutlined, PrinterOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs, { type Dayjs } from 'dayjs';
import { api, newIdemKey, type List } from '../../api/client';
import { useOwners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { esc, printHtml } from '../../lib/printHtml';

interface Line { kind: string; ref: string; desc: string; basis: string; amount: string }
interface Statement {
  owner_id: number; owner_name: string; period: string; billing_mode: string; storage_fee: string; min_charge_topup: string; overflow_fee: string;
  handling_fee: string; total_amount: string; lines: Line[]; issued?: { statement_no: string; issued_at: string; status: string };
}
type Hist = { id: number; statement_no: string; owner_id: number; owner_name: string; period: string; total_amount: string; status: string; issued_at: string; issued_by: string };
const KIND: Record<string, { label: string; color: string }> = {
  STORAGE: { label: '冷藏费', color: 'blue' }, MIN_TOPUP: { label: '起租补差', color: 'orange' }, OVERFLOW: { label: '超仓费', color: 'red' }, HANDLING: { label: '装卸费', color: 'green' },
};
const money = (v: string | number) => `¥ ${Number(v).toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;

export function BillingPage() {
  const { message, modal } = App.useApp();
  const qc = useQueryClient();
  const { data: owners } = useOwners(true);
  const tpl = (owners ?? []).filter((o) => !o.is_self_operated);
  const [ownerId, setOwnerId] = useState<number>();
  const [period, setPeriod] = useState<Dayjs>(dayjs().subtract(1, 'month'));
  const [st, setSt] = useState<Statement | null>(null);
  const hist = useQuery({ queryKey: ['statements'], queryFn: () => api.get<List<Hist>>('/api/v1/billing/statements'), select: (d) => d.items });

  const req = () => ({ owner_id: ownerId, period: period.format('YYYY-MM') });
  const preview = useMutation({ mutationFn: () => api.post<Statement>('/api/v1/billing/statement/preview', req()), onSuccess: setSt, onError: (e: Error) => { message.error(e.message); } });
  const issue = useMutation({
    mutationFn: () => api.post<Statement>('/api/v1/billing/statement/issue', req(), newIdemKey()),
    onSuccess: (s) => { setSt(s); qc.invalidateQueries({ queryKey: ['statements'] }); message.success(`已出账 ${s.issued?.statement_no}`); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const periodOpen = !period.endOf('month').isBefore(dayjs(), 'day');
  const confirmIssue = () => modal.confirm({
    title: `确认出具 ${st?.owner_name} ${st?.period} 对账单？`, content: `合计 ${money(st!.total_amount)}。出账后明细固化，相关装卸费不再计入其他账单，同一账期不可重复出账。`,
    okText: '确认出账', onOk: () => issue.mutateAsync(),
  });
  const print = () => {
    if (!st) return;
    const rows = st.lines.map((l) => `<tr><td>${esc(KIND[l.kind]?.label ?? l.kind)}</td><td>${esc(l.ref)}</td><td>${esc(l.desc)}</td><td>${esc(l.basis)}</td><td class="num">${esc(Number(l.amount).toFixed(2))}</td></tr>`).join('');
    printHtml(`对账单 ${st.owner_name} ${st.period}`, `
      <h1>冷库仓储服务月度对账单</h1>
      <div class="meta"><span>客户：${esc(st.owner_name)}</span><span>账期：${esc(st.period)}</span><span>单号：${esc(st.issued?.statement_no ?? '（预览，未出账）')}</span><span>打印：${esc(dayjs().format('YYYY-MM-DD HH:mm'))}</span></div>
      <table><thead><tr><th>费用类型</th><th>单据/批次</th><th>摘要</th><th>计费依据</th><th>金额(元)</th></tr></thead><tbody>${rows || '<tr><td colspan="5">本期无费用</td></tr>'}</tbody></table>
      <div class="total">冷藏费 ${esc(st.storage_fee)} ＋ 起租补差 ${esc(st.min_charge_topup)} ＋ 超仓费 ${esc(st.overflow_fee)} ＋ 装卸费 ${esc(st.handling_fee)} ＝ 合计 ${esc(Number(st.total_amount).toFixed(2))} 元</div>
      <div class="sign"><span>仓储方（盖章）：__________</span><span>客户确认（签字盖章）：__________</span></div>`);
  };

  return (
    <div className="page">
      <PageHead title="3PL 月结对账单" sub="按合同计费：零租按日按吨（日终快照）+ 最低起租补差 / 包托月租 + 超仓 / 装卸增值费；先预览，账期结束后确认出账" />
      <Card size="small">
        <Space wrap>
          <Select placeholder="选择代管货主" style={{ width: 220 }} value={ownerId} onChange={(v) => { setOwnerId(v); setSt(null); }} options={tpl.map((o) => ({ value: o.id, label: o.owner_name }))} />
          <DatePicker picker="month" value={period} allowClear={false} onChange={(v) => { if (v) { setPeriod(v); setSt(null); } }} disabledDate={(d) => d.isAfter(dayjs(), 'month')} />
          <Button type="primary" icon={<CalculatorOutlined />} disabled={!ownerId} loading={preview.isPending} onClick={() => preview.mutate()}>计算预览</Button>
        </Space>
      </Card>

      {st ? (
        <Card size="small" title={<Space>{st.owner_name} · {st.period}{st.issued ? <Tag color="green">已出账 {st.issued.statement_no}</Tag> : <Tag color="orange">预览</Tag>}</Space>}
          extra={<Space>
            <Button icon={<PrinterOutlined />} onClick={print}>打印</Button>
            {!st.issued && <Button type="primary" icon={<AuditOutlined />} disabled={periodOpen} loading={issue.isPending} onClick={confirmIssue}>确认出账</Button>}
          </Space>}>
          {!st.issued && periodOpen && <Alert type="warning" showIcon style={{ marginBottom: 10 }} message="账期尚未结束：当前金额为截至今日的预估，月末后方可出账。" />}
          {st.issued && <Alert type="success" showIcon style={{ marginBottom: 10 }} message={`出账时间 ${dayjs(st.issued.issued_at).format('YYYY-MM-DD HH:mm')}，以下为出账时固化的明细，不受合同后续调整影响。`} />}
          <Descriptions size="small" bordered column={5} style={{ marginBottom: 12 }}>
            <Descriptions.Item label="冷藏费">{money(st.storage_fee)}</Descriptions.Item>
            <Descriptions.Item label="起租补差">{money(st.min_charge_topup)}</Descriptions.Item>
            <Descriptions.Item label="超仓费">{money(st.overflow_fee)}</Descriptions.Item>
            <Descriptions.Item label="装卸费">{money(st.handling_fee)}</Descriptions.Item>
            <Descriptions.Item label="合计"><Typography.Text strong style={{ fontSize: 16 }}>{money(st.total_amount)}</Typography.Text></Descriptions.Item>
          </Descriptions>
          <Table<Line> size="small" rowKey={(l, i) => `${l.kind}-${l.ref}-${i}`} dataSource={st.lines} pagination={false} locale={{ emptyText: '本期无费用' }} columns={[
            { title: '类型', dataIndex: 'kind', width: 100, render: (v) => <Tag color={KIND[v]?.color}>{KIND[v]?.label ?? v}</Tag> },
            { title: '单据 / 批次', dataIndex: 'ref', render: (v) => <span className="mono">{v}</span> }, { title: '摘要', dataIndex: 'desc' },
            { title: '计费依据', dataIndex: 'basis', render: (v) => <span style={{ color: '#64748b' }}>{v}</span> },
            { title: '金额', dataIndex: 'amount', align: 'right', render: (v) => <span className="mono">{Number(v).toFixed(2)}</span> },
          ]} />
        </Card>
      ) : (
        <Card size="small"><Empty description={tpl.length ? '选择货主与账期后点击"计算预览"' : '尚无 3PL 代管货主，请先在基础资料中新增'} /></Card>
      )}

      <Card size="small" title="已出账单">
        <Table<Hist> size="small" rowKey="id" loading={hist.isLoading} dataSource={hist.data} pagination={{ pageSize: 10 }} locale={{ emptyText: '暂无' }}
          onRow={(h) => ({ style: { cursor: 'pointer' }, onClick: () => { setOwnerId(h.owner_id); setPeriod(dayjs(h.period + '-01')); api.post<Statement>('/api/v1/billing/statement/preview', { owner_id: h.owner_id, period: h.period }).then(setSt); } })}
          columns={[
            { title: '单号', dataIndex: 'statement_no', render: (v) => <span className="mono">{v}</span> }, { title: '货主', dataIndex: 'owner_name' }, { title: '账期', dataIndex: 'period' },
            { title: '合计', dataIndex: 'total_amount', align: 'right', render: (v) => <b className="mono">{Number(v).toFixed(2)}</b> },
            { title: '状态', dataIndex: 'status', render: (v) => <Tag color={v === 'PAID' ? 'green' : 'blue'}>{v === 'PAID' ? '已收款' : '已出账'}</Tag> },
            { title: '出账人', dataIndex: 'issued_by' }, { title: '出账时间', dataIndex: 'issued_at', render: (v) => dayjs(v).format('YYYY-MM-DD HH:mm') },
          ]} />
      </Card>
      <Row><Col span={24}><Typography.Text type="secondary" style={{ fontSize: 12 }}>口径：最低起租天数在批次出清当月一次性补差，补差基数为该批次历史日均已计提冷藏费（当天进出按初始吨位 × 单价）。</Typography.Text></Col></Row>
    </div>
  );
}
