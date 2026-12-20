import { useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Checkbox, Col, DatePicker, Drawer, Empty, Input, Row, Segmented, Select, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { CheckCircleFilled, DownloadOutlined, ExclamationCircleFilled, InboxOutlined, LoginOutlined, LogoutOutlined, SwapOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { useQuery } from '@tanstack/react-query';
import dayjs, { type Dayjs } from 'dayjs';
import { D } from '@cold/shared-core';
import { api } from '../../api/client';
import { useOwners } from '../../api/hooks';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { locale, t } from '../../i18n';

interface Qty { qty: number; kg: string; cost?: string }
interface MRow {
  key: string; owner_id: number; owner_name: string; self_operated: boolean; sku_id?: number; sku_code?: string; sku_name?: string; batch_id?: number; batch_no?: string; exp_date?: string;
  open: Qty; buckets: Record<string, Qty>; other: Qty; close: Qty; sales_amount?: string; reconciled: boolean;
}
interface MResp { from: string; to: string; group_by: string; show_cost: boolean; rows: MRow[]; total: MRow; unreconciled: number; bucket_keys: string[] }
interface Detail { operated_at: string; tx_type: string; ref_order_no: string; batch_no: string; lpn_code: string; loc_code: string | null; change_qty: number; change_weight_kg: string; cost: string | null; weight_source: string; operator: string | null; remark: string | null }
type Measure = 'kg' | 'qty' | 'cost';

// 栏目：收入为正、发出为负（与流水符号一致）
const SECTIONS: { key: string; label: string; group: 'open' | 'in' | 'out' | 'adj' | 'close' }[] = [
  { key: 'in_purchase', label: '采购 / 代管入库', group: 'in' }, { key: 'in_return', label: '客户退回', group: 'in' },
  { key: 'out_sales', label: '销售 / 代管出库', group: 'out' }, { key: 'out_supplier', label: '退供应商', group: 'out' },
  { key: 'out_damage', label: '质检报损', group: 'out' }, { key: 'out_shrink', label: '自然干耗', group: 'out' }, { key: 'adjust', label: '盘点调整', group: 'adj' },
];
const TX_LABEL: Record<string, string> = { INBOUND: '入库', INIT_INVENTORY: '期初建账', OUTBOUND: '出库', RETURN_IN: '客户退回', RETURN_OUT: '退供应商', DAMAGE: '质检报损', SHRINKAGE_AUTO: '自然干耗', CYCLE_ADJUST: '盘点调整', QC_RELEASE: '质检放行' };
const TX_COLOR: Record<string, string> = { INBOUND: 'green', INIT_INVENTORY: 'green', RETURN_IN: 'cyan', OUTBOUND: 'blue', RETURN_OUT: 'purple', DAMAGE: 'red', SHRINKAGE_AUTO: 'orange', CYCLE_ADJUST: 'gold' };

const fmt = (v: number, d = 0) => v.toLocaleString(locale, { minimumFractionDigits: d, maximumFractionDigits: d });
const val = (q: Qty | undefined, m: Measure) => (q ? (m === 'qty' ? q.qty : m === 'kg' ? Number(q.kg) : q.cost == null ? null : Number(q.cost)) : 0);
const show = (v: number | null, m: Measure, signed = false) => {
  if (v == null) return <span style={{ color: '#cbd5e1' }}>—</span>;
  if (v === 0) return <span style={{ color: '#cbd5e1' }}>0</span>;
  const s = fmt(Math.abs(v), m === 'qty' ? 0 : m === 'kg' ? 1 : 2);
  const neg = v < 0;
  return <span className="mono" style={{ color: signed ? (neg ? '#dc2626' : '#16a34a') : undefined }}>{signed ? (neg ? '−' : '+') : ''}{m === 'cost' ? '¥' : ''}{s}</span>;
};

function DetailDrawer({ row, range, onClose }: { row: MRow; range: [Dayjs, Dayjs]; onClose: () => void }) {
  const q = `from=${range[0].format('YYYY-MM-DD')}&to=${range[1].format('YYYY-MM-DD')}&owner_id=${row.owner_id}&sku_id=${row.sku_id ?? 0}&batch_id=${row.batch_id ?? 0}`;
  const d = useQuery({ queryKey: ['stock-movement-detail', q], queryFn: () => api.get<{ items: Detail[] }>(`/api/v1/reports/stock-movement/detail?${q}`), select: (x) => x.items });
  const title = [row.owner_name, row.sku_name, row.batch_no].filter(Boolean).join(' · ');
  return (
    <Drawer width={1180} open onClose={onClose} mask={false} title={<Space>{t('流水明细')}<span style={{ fontWeight: 400, color: '#64748b' }}>{title}</span></Space>}>
      <Typography.Paragraph type="secondary">{t('{0} 至 {1} 的全部库存变动（不含整托移库）；按时间先后排列。', [range[0].format('YYYY-MM-DD'), range[1].format('YYYY-MM-DD')])}</Typography.Paragraph>
      <Table<Detail> size="small" rowKey={(r, i) => `${r.operated_at}-${i}`} loading={d.isLoading} dataSource={d.data} pagination={{ pageSize: 20, showSizeChanger: false }} scroll={{ x: row.batch_id ? 1120 : 1330 }} columns={[
        { title: t('时间'), dataIndex: 'operated_at', width: 130, render: (v) => <span className="mono">{dayjs(v).format('MM-DD HH:mm')}</span> },
        { title: t('类型'), dataIndex: 'tx_type', width: 110, render: (v) => <Tag color={TX_COLOR[v]} bordered={false}>{t(TX_LABEL[v] ?? v)}</Tag> },
        { title: t('单号'), dataIndex: 'ref_order_no', width: 210, render: (v) => <span className="mono" style={{ fontSize: 13, whiteSpace: 'nowrap' }}>{v}</span> },
        ...(row.batch_id ? [] : [{ title: t('批次'), dataIndex: 'batch_no', width: 210, render: (v: string) => <span className="mono" style={{ fontSize: 13, whiteSpace: 'nowrap' }}>{v}</span> }]),
        { title: t('托盘 / 库位'), width: 240, render: (_, r) => <span className="mono" style={{ fontSize: 13, whiteSpace: 'nowrap' }}>{r.lpn_code}<br /><span style={{ color: '#94a3b8' }}>{r.loc_code ?? ''}</span></span> },
        { title: t('件数'), dataIndex: 'change_qty', align: 'right', width: 80, render: (v) => show(v, 'qty', true) },
        { title: t('重量 kg'), dataIndex: 'change_weight_kg', align: 'right', width: 110, render: (v) => show(Number(v), 'kg', true) },
        { title: t('成本'), dataIndex: 'cost', align: 'right', width: 110, render: (v) => (v == null ? <span style={{ color: '#cbd5e1' }}>—</span> : show(Number(v), 'cost', true)) },
        { title: t('经办'), dataIndex: 'operator', width: 100 }, { title: t('备注'), dataIndex: 'remark', width: 150, ellipsis: true },
      ]} />
    </Drawer>
  );
}

export function StockMovementPage() {
  const { message } = App.useApp();
  const [range, setRange] = useState<[Dayjs, Dayjs]>([dayjs().startOf('month'), dayjs()]);
  const [group, setGroup] = useState<'sku' | 'batch' | 'owner'>('sku');
  const [owner, setOwner] = useState<number>();
  const [onlyMove, setOnlyMove] = useState(false);
  const [measure, setMeasure] = useState<Measure>('kg');
  const [kw, setKw] = useState('');
  const [sel, setSel] = useState<MRow | null>(null);
  const [exporting, setExporting] = useState(false);
  const owners = useOwners(true).data;
  const qs = `from=${range[0].format('YYYY-MM-DD')}&to=${range[1].format('YYYY-MM-DD')}&group_by=${group}&owner_id=${owner ?? 0}&only_move=${onlyMove ? 1 : 0}`;
  const rep = useQuery({ queryKey: ['stock-movement', qs], queryFn: () => api.get<MResp>(`/api/v1/reports/stock-movement?${qs}`) });
  const data = rep.data;
  const m: Measure = measure === 'cost' && !data?.show_cost ? 'kg' : measure;
  const rows = useMemo(() => (data?.rows ?? []).filter((r) => !kw || `${r.owner_name}${r.sku_code ?? ''}${r.sku_name ?? ''}${r.batch_no ?? ''}`.toLowerCase().includes(kw.toLowerCase())), [data, kw]);

  const sumGroup = (r: MRow | undefined, g: 'in' | 'out', mm: Measure) => SECTIONS.filter((s) => s.group === g).reduce<number | null>((a, s) => {
    const v = val(r?.buckets[s.key], mm); return a == null || v == null ? null : a + v; }, 0);
  const tot = data?.total;
  const unit = m === 'qty' ? t('件') : m === 'kg' ? 'kg' : '';
  const kpiVal = (v: number | null) => (v == null ? '—' : m === 'cost' ? `¥${fmt(v, 0)}` : m === 'kg' ? fmt(v / 1000, 1) : fmt(v));
  const kpiUnit = m === 'kg' ? t('吨') : m === 'qty' ? t('件') : undefined;

  const keyCols: ColumnsType<MRow> = [
    { title: t('货主'), dataIndex: 'owner_name', fixed: 'left', width: 150, ellipsis: true, render: (v, r) => <Space size={4}>{v}{!r.self_operated && <Tag bordered={false}>{t('代管')}</Tag>}</Space> },
    ...(group !== 'owner' ? [{ title: t('商品'), key: 'sku', fixed: 'left' as const, width: 200, ellipsis: true, render: (_: unknown, r: MRow) => <span>{r.sku_name}<span className="mono" style={{ color: '#94a3b8', marginLeft: 6, fontSize: 13 }}>{r.sku_code}</span></span> }] : []),
    ...(group === 'batch' ? [{ title: t('批次 / 到期'), key: 'batch', fixed: 'left' as const, width: 200, render: (_: unknown, r: MRow) => <span className="mono" style={{ fontSize: 13 }}>{r.batch_no}<br /><span style={{ color: '#94a3b8' }}>{r.exp_date}</span></span> }] : []),
  ];
  const numCol = (key: string, title: string, get: (r: MRow) => Qty | undefined, signed: boolean, strong = false) => ({
    title, key, align: 'right' as const, width: 120,
    sorter: (a: MRow, b: MRow) => (val(get(a), m) ?? 0) - (val(get(b), m) ?? 0),
    render: (_: unknown, r: MRow) => (strong ? <b>{show(val(get(r), m), m, signed)}</b> : show(val(get(r), m), m, signed)),
  });
  const columns: ColumnsType<MRow> = [
    ...keyCols,
    numCol('open', t('期初'), (r) => r.open, false, true),
    { title: <span style={{ color: '#16a34a' }}>{t('本期收入')}</span>, children: SECTIONS.filter((s) => s.group === 'in').map((s) => numCol(s.key, t(s.label), (r) => r.buckets[s.key], true)) },
    { title: <span style={{ color: '#dc2626' }}>{t('本期发出')}</span>, children: SECTIONS.filter((s) => s.group === 'out').map((s) => numCol(s.key, t(s.label), (r) => r.buckets[s.key], true)) },
    numCol('adjust', t('盘点调整'), (r) => r.buckets.adjust, true),
    numCol('close', t('期末'), (r) => r.close, false, true),
    ...(data?.show_cost ? [{ title: <Tooltip title={t('销售出库金额 − 客户退回金额（按原售价），仅自营')}>{t('销售收入')}</Tooltip>, key: 'sales', align: 'right' as const, width: 130,
      render: (_: unknown, r: MRow) => (r.sales_amount == null ? <span style={{ color: '#cbd5e1' }}>—</span> : <span className="mono">¥{fmt(Number(r.sales_amount), 2)}</span>) }] : []),
    { title: t('账实'), key: 'rec', width: 64, align: 'center', render: (_, r) => (r.reconciled ? <CheckCircleFilled style={{ color: '#16a34a' }} />
      : <Tooltip title={t('期末 + 期后变动 ≠ 当前库存，请核查')}><ExclamationCircleFilled style={{ color: '#dc2626' }} /></Tooltip>) },
  ];
  const leafCount = keyCols.length + 1 + SECTIONS.length + 2 + (data?.show_cost ? 1 : 0);

  const exportXlsx = async () => {
    setExporting(true);
    try { await api.download(`/api/v1/reports/stock-movement.xlsx?${qs}`, `stock-movement_${range[0].format('YYYYMMDD')}_${range[1].format('YYYYMMDD')}.xlsx`); }
    catch (e) { message.error((e as Error).message); }
    finally { setExporting(false); }
  };

  return (
    <div className="page">
      <PageHead title={t('收发存汇总')} sub={t('按期间汇总期初、本期收入、本期发出与期末（件数 / 重量 / 成本），全部取自库存流水；期末与当前库存逐行核对。成本按批次采购单价个别计价，代管货物不计成本。')}
        extra={<Button icon={<DownloadOutlined />} loading={exporting} onClick={exportXlsx} disabled={!rows.length}>{t('导出 Excel')}</Button>} />
      <Card size="small">
        <Space wrap size={12}>
          <DatePicker.RangePicker value={range} allowClear={false} onChange={(v) => v?.[0] && v[1] && setRange([v[0], v[1]])} disabledDate={(d) => d.isAfter(dayjs(), 'day')}
            presets={[{ label: t('本月'), value: [dayjs().startOf('month'), dayjs()] }, { label: t('上月'), value: [dayjs().subtract(1, 'month').startOf('month'), dayjs().subtract(1, 'month').endOf('month')] },
              { label: t('近 7 天'), value: [dayjs().subtract(6, 'day'), dayjs()] }, { label: t('近 30 天'), value: [dayjs().subtract(29, 'day'), dayjs()] }, { label: t('本年'), value: [dayjs().startOf('year'), dayjs()] }]} />
          <Select allowClear placeholder={t('全部货主')} style={{ width: 200 }} value={owner} onChange={setOwner} options={owners?.map((o) => ({ value: o.id, label: o.owner_name }))} />
          <Segmented value={group} onChange={(v) => setGroup(v as typeof group)} options={[{ label: t('按商品'), value: 'sku' }, { label: t('按批次'), value: 'batch' }, { label: t('按货主'), value: 'owner' }]} />
          <Segmented value={m} onChange={(v) => setMeasure(v as Measure)} options={[{ label: t('重量'), value: 'kg' }, { label: t('件数'), value: 'qty' }, ...(data?.show_cost ? [{ label: t('成本'), value: 'cost' }] : [])]} />
          <Checkbox checked={onlyMove} onChange={(e) => setOnlyMove(e.target.checked)}>{t('只看本期有发生额')}</Checkbox>
          <Input.Search allowClear placeholder={t('货主 / 商品 / 批次')} style={{ width: 220 }} onChange={(e) => setKw(e.target.value)} />
        </Space>
      </Card>
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<InboxOutlined />} color="#64748b" label={t('期初')} value={kpiVal(val(tot?.open, m))} unit={kpiUnit} /></Col>
        <Col span={6}><Kpi icon={<LoginOutlined />} color="#16a34a" label={t('本期收入')} value={kpiVal(sumGroup(tot, 'in', m))} unit={kpiUnit} foot={t('采购 / 代管入库 + 客户退回')} /></Col>
        <Col span={6}><Kpi icon={<LogoutOutlined />} color="#dc2626" label={t('本期发出')} value={kpiVal(((x) => (x == null ? null : -x))(sumGroup(tot, 'out', m)))} unit={kpiUnit} foot={t('出库 + 退供应商 + 报损 + 干耗')} /></Col>
        <Col span={6}><Kpi icon={<SwapOutlined />} color="#1062d6" label={t('期末')} value={kpiVal(val(tot?.close, m))} unit={kpiUnit}
          foot={data ? (data.unreconciled ? <span style={{ color: '#dc2626' }}>{t('{0} 行账实不符', [data.unreconciled])}</span> : <span style={{ color: '#16a34a' }}>{t('与库存台账逐行一致')}</span>) : undefined} /></Col>
      </Row>
      {data && !data.show_cost && <Alert type="info" showIcon message={t('成本与销售收入需要「批次真实净利」权限，当前只显示件数与重量。')} />}
      <Card size="small" title={<Space>{t('明细')}{data && <Badge count={rows.length} overflowCount={9999} color="#94a3b8" />}<Typography.Text type="secondary" style={{ fontWeight: 400 }}>{t('点击行查看流水明细')}{unit && ` · ${t('单位')}：${unit}`}</Typography.Text></Space>}>
        <Table<MRow> size="small" rowKey="key" loading={rep.isLoading} dataSource={rows} bordered pagination={{ pageSize: 30, showSizeChanger: false }} scroll={{ x: 'max-content' }}
          locale={{ emptyText: <Empty description={t('该期间没有库存与变动')} /> }} columns={columns}
          onRow={(r) => ({ onClick: () => setSel(r), style: { cursor: 'pointer' } })}
          summary={() => (tot && rows.length ? (
            <Table.Summary fixed>
              <Table.Summary.Row style={{ background: '#f6f8fc', fontWeight: 600 }}>
                <Table.Summary.Cell index={0} colSpan={keyCols.length}>{kw ? t('合计（全部行）') : t('合计')}</Table.Summary.Cell>
                <Table.Summary.Cell index={1} align="right">{show(val(tot.open, m), m)}</Table.Summary.Cell>
                {SECTIONS.map((s, i) => <Table.Summary.Cell key={s.key} index={2 + i} align="right">{show(val(tot.buckets[s.key], m), m, true)}</Table.Summary.Cell>)}
                <Table.Summary.Cell index={leafCount - 2 - (data?.show_cost ? 1 : 0)} align="right">{show(val(tot.close, m), m)}</Table.Summary.Cell>
                {data?.show_cost && <Table.Summary.Cell index={leafCount - 2} align="right">{tot.sales_amount == null ? '—' : <span className="mono">¥{fmt(Number(tot.sales_amount), 2)}</span>}</Table.Summary.Cell>}
                <Table.Summary.Cell index={leafCount - 1} align="center">{tot.reconciled ? <CheckCircleFilled style={{ color: '#16a34a' }} /> : <ExclamationCircleFilled style={{ color: '#dc2626' }} />}</Table.Summary.Cell>
              </Table.Summary.Row>
            </Table.Summary>) : null)} />
        {tot && Number(tot.other.kg) !== 0 && <Alert style={{ marginTop: 8 }} type="warning" showIcon message={t('有 {0} kg 变动未归入任何栏目，请联系管理员', [D(tot.other.kg).toFixed(3)])} />}
      </Card>
      {sel && <DetailDrawer row={sel} range={range} onClose={() => setSel(null)} />}
    </div>
  );
}
