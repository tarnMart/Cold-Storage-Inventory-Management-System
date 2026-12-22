import { useMemo, useState } from 'react';
import { Alert, Button, Card, Col, Row, Segmented, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { AlertOutlined, FallOutlined, FundOutlined, RiseOutlined, ExperimentOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { D, sum } from '@cold/shared-core';
import { api, type List } from '../../api/client';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { CountUp } from '../../components/CountUp';
import { EChart, echarts, type EOption } from '../../components/EChart';
import { t, locale } from '../../i18n';

interface Row {
  batch_no: string; sku_name: string; inbound_date: string; exp_date: string; age_days: number; cleared: boolean;
  init_weight_kg: string; shipped_kg: string; eod_weight_kg: string; unit_cost: string; ref_price: string; revenue: string; purchase_cost: string;
  holding_cost: string; handling_cost: string; net_profit: string; margin_pct: string; shrink_kg: string; shrink_rate_pct: string; shrink_loss: string;
  shrink_abnormal: boolean; break_even_days: number | null; break_even_alert: boolean;
  cust_return_kg: string; supplier_return_kg: string; damage_kg: string; damage_loss: string;
}
const money = (v: string | number, dp = 0) => `¥${D(v).toNumber().toLocaleString(locale, { minimumFractionDigits: dp, maximumFractionDigits: dp })}`;
const g = (a: string, b: string) => new echarts.graphic.LinearGradient(0, 0, 1, 0, [{ offset: 0, color: a }, { offset: 1, color: b }]);

export function ProfitPage() {
  const { data, isLoading } = useQuery({ queryKey: ['batch-profit'], queryFn: () => api.get<List<Row>>('/api/v1/bi/batch-profit'), select: (d) => d.items });
  const [mode, setMode] = useState<'all' | 'cleared' | 'stock' | 'alert'>('all');
  const all = data ?? [];
  const cleared = all.filter((r) => r.cleared), stock = all.filter((r) => !r.cleared);
  const alerts = all.filter((r) => r.break_even_alert || r.shrink_abnormal);
  // 预警按商品聚合，避免逐批次刷屏
  const alertBySku = useMemo(() => {
    const m = new Map<string, Row[]>();
    stock.filter((r) => r.break_even_alert).forEach((r) => m.set(r.sku_name, [...(m.get(r.sku_name) ?? []), r]));
    return [...m.entries()].map(([sku, rs]) => ({ sku, batches: rs.length, ton: D(sum(rs.map((r) => r.eod_weight_kg))).div(1000).toFixed(2),
      price: rs[0].ref_price, cost: rs[0].unit_cost, below: D(rs[0].ref_price).lessThan(rs[0].unit_cost), minDays: Math.min(...rs.map((r) => r.break_even_days ?? 999)) }));
  }, [stock]);
  const rows = mode === 'cleared' ? cleared : mode === 'stock' ? stock : mode === 'alert' ? alerts : all;
  const realized = D(sum(cleared.map((r) => r.net_profit), 2));
  const avgMargin = D(sum(cleared.map((r) => r.purchase_cost), 2)).greaterThan(0) ? realized.div(sum(cleared.map((r) => r.purchase_cost), 2)).times(100) : D(0);

  // 按商品汇总净利（已清 + 在库盯市），条形图展示
  const bySku = useMemo<EOption>(() => {
    const m = new Map<string, number>();
    all.forEach((r) => m.set(r.sku_name, (m.get(r.sku_name) ?? 0) + D(r.net_profit).toNumber()));
    const items = [...m.entries()].sort((a, b) => a[1] - b[1]);
    return {
      tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v: number) => money(v) },
      grid: { left: 150, right: 70, top: 8, bottom: 8 },
      xAxis: { type: 'value', show: false }, yAxis: { type: 'category', data: items.map((i) => i[0]), axisTick: { show: false }, axisLine: { show: false }, axisLabel: { color: '#475569' } },
      series: [{ type: 'bar', barWidth: 14, data: items.map((i) => ({ value: Math.round(i[1]), itemStyle: { borderRadius: 7, color: i[1] >= 0 ? g('#93c5fd', '#1062d6') : g('#fecaca', '#dc2626') } })),
        label: { show: true, position: 'right', color: '#0f172a', formatter: (p: { value: number }) => money(p.value) } }],
    };
  }, [all]);

  return (
    <div className="page">
      <PageHead title={t('批次真实净利')} sub={t('自营批次全生命周期穿透：销售收入 − 采购成本 − 日库租与电费分摊 − 装卸费；在库部分按近 7 日成交均价盯市')} />
      <Row gutter={12}>
        <Col span={6}><Kpi icon={<RiseOutlined />} color="#1062d6" label={t('已清批次实现净利')} value={<CountUp value={realized.toNumber()} />} unit={t('元')} foot={t('{0} 个批次', [cleared.length])} /></Col>
        <Col span={6}><Kpi icon={<FundOutlined />} color="#16a34a" label={t('平均净利率（对采购成本）')} value={<CountUp value={avgMargin.toNumber()} decimals={2} />} unit="%" /></Col>
        <Col span={6}><Kpi icon={<ExperimentOutlined />} color="#d97706" label={t('干耗隐性折损')} value={<CountUp value={D(sum(all.map((r) => r.shrink_loss), 2)).toNumber()} />} unit={t('元')}
          foot={t('{0} kg · 异常 {1} 批', [D(sum(all.map((r) => r.shrink_kg))).toFixed(1), all.filter((r) => r.shrink_abnormal).length])} /></Col>
        <Col span={6}><Kpi icon={<AlertOutlined />} color={stock.some((r) => r.break_even_alert) ? '#dc2626' : '#64748b'} label={t('压货保本预警（≤15 天）')}
          value={<CountUp value={stock.filter((r) => r.break_even_alert).length} />} unit={t('批')} foot={t('在库 {0} 批', [stock.length])} /></Col>
      </Row>
      {stock.some((r) => r.break_even_alert) && (
        <Alert type="error" showIcon icon={<FallOutlined />} message={t('压货清仓预警')}
          action={<Button size="small" danger onClick={() => setMode('alert')}>{t('查看预警批次')}</Button>}
          description={<Space direction="vertical" size={2}>{alertBySku.map((g) => (
            <span key={g.sku}><b>{g.sku}</b>{t('：')}{g.batches} {t('批共')} {g.ton} {t('吨，参考价 ¥')}{g.price}/kg {g.below ? t('已低于') : t('接近')}{t('采购价 ¥')}{g.cost}{t('/kg， 最短保本')} {g.minDays === 0 ? t('已亏损') : t('{0} 天', [g.minDays])}{t('，建议优先促销清仓')}</span>))}</Space>} />
      )}
      <Row gutter={12}>
        <Col xs={24} xl={9}>
          <Card size="small" title={t('按商品净利贡献')} styles={{ body: { padding: '8px 12px' } }}>
            <EChart option={bySku} height={Math.max(220, 34 * new Set(all.map((r) => r.sku_name)).size)} />
          </Card>
        </Col>
        <Col xs={24} xl={15}>
          <Card size="small" title={t('批次明细')} extra={<Segmented size="small" value={mode} onChange={(v) => setMode(v as typeof mode)} options={[
            { label: t('全部 {0}', [all.length]), value: 'all' }, { label: t('已清 {0}', [cleared.length]), value: 'cleared' }, { label: t('在库 {0}', [stock.length]), value: 'stock' }, { label: t('预警 {0}', [alerts.length]), value: 'alert' }]} />}>
            <Table<Row> size="small" rowKey="batch_no" loading={isLoading} dataSource={rows} pagination={{ pageSize: 12, showSizeChanger: false }} scroll={{ x: 'max-content' }}
              rowClassName={(r) => (r.break_even_alert ? 'row-warn' : '')}
              columns={[
                { title: t('商品 / 批次'), fixed: 'left', width: 250, render: (_, r) => <div><b>{r.sku_name}</b><div className="mono" style={{ fontSize: 14, color: '#94a3b8', whiteSpace: 'nowrap' }}>{r.batch_no}</div></div> },
                { title: t('状态'), width: 110, render: (_, r) => (r.cleared ? <Tag color="green">{t('已清')}</Tag> : <Tag color="blue">{t('在库')} {r.age_days}{t('天')}</Tag>) },
                { title: t('入库 kg'), dataIndex: 'init_weight_kg', align: 'right', render: (v) => <span className="mono">{D(v).toFixed(0)}</span> },
                { title: t('采购价'), dataIndex: 'unit_cost', align: 'right', render: (v) => `¥${v}` },
                { title: t('销售收入'), dataIndex: 'revenue', align: 'right', sorter: (a, b) => D(a.revenue).cmp(b.revenue), render: (v) => money(v) },
                { title: <Tooltip title={t('日库租 + 制冷电费两级分摊')}>{t('持有成本')}</Tooltip>, dataIndex: 'holding_cost', align: 'right', render: (v) => money(v) },
                { title: t('装卸费'), dataIndex: 'handling_cost', align: 'right', render: (v) => money(v) },
                { title: <Tooltip title={t('已清=实现净利；在库=按参考价盯市的浮动净利')}>{t('净利')}</Tooltip>, dataIndex: 'net_profit', align: 'right', defaultSortOrder: 'descend',
                  sorter: (a, b) => D(a.net_profit).cmp(b.net_profit), render: (v, r) => <b className="mono" style={{ color: D(v).isNegative() ? '#dc2626' : '#0f172a' }}>{money(v)}{!r.cleared && <sup style={{ color: '#94a3b8' }}> {t('估')}</sup>}</b> },
                { title: t('净利率'), dataIndex: 'margin_pct', align: 'right', sorter: (a, b) => D(a.margin_pct).cmp(b.margin_pct),
                  render: (v) => <Tag color={D(v).isNegative() ? 'red' : D(v).greaterThan(15) ? 'green' : 'default'} bordered={false}>{v}%</Tag> },
                { title: t('干耗'), dataIndex: 'shrink_rate_pct', align: 'right', render: (v, r) => <Space size={4}><span className="mono">{v}%</span>{r.shrink_abnormal && <Tag color="orange" bordered={false}>{t('异常')}</Tag>}
                  {(Number(r.cust_return_kg) > 0 || Number(r.supplier_return_kg) > 0 || Number(r.damage_kg) > 0) && <Tooltip title={<div>
                    {Number(r.cust_return_kg) > 0 && <div>{t('客户退回')} {Number(r.cust_return_kg).toFixed(1)} {t('kg（已从净发货中扣除）')}</div>}
                    {Number(r.supplier_return_kg) > 0 && <div>{t('退给供应商')} {Number(r.supplier_return_kg).toFixed(1)} {t('kg（不计采购成本）')}</div>}
                    {Number(r.damage_kg) > 0 && <div>{t('质检报损')} {Number(r.damage_kg).toFixed(1)} {t('kg · 折损')} {money(r.damage_loss)}{t('（不计入干耗）')}</div>}</div>}>
                    <Tag color={Number(r.damage_kg) > 0 ? 'red' : 'geekblue'} bordered={false}>{Number(r.damage_kg) > 0 ? t('报损') : t('退货')}</Tag></Tooltip>}</Space> },
                { title: t('保本天数'), dataIndex: 'break_even_days', align: 'right', render: (v, r) => (r.cleared ? <span style={{ color: '#cbd5e1' }}>—</span> : v === null ? '-' :
                  <Tag color={r.break_even_alert ? 'red' : v < 45 ? 'orange' : 'default'} bordered={false}>{v === 0 ? t('已亏损') : t('{0} 天', [v])}</Tag>) },
              ]} />
          </Card>
        </Col>
      </Row>
      <Typography.Text type="secondary" style={{ fontSize: 14 }}>
        {t('口径：干耗已体现在"出库实重 < 入库实重"的收入差额中，不重复扣减，单独列示隐性折损 = 干耗重 × 采购价。收入与净发货已扣客户退货；退给供应商的部分不计采购成本；质检报损单列，不计入干耗。干耗异常 = 实际干耗率 > 品类月标准 × 1.5 × 库龄/30。 剩余保本天数 = ⌊((参考价 − 采购价) × 在库重 − 已摊持有成本) ÷ 近 7 日日均持有成本⌋。')}
      </Typography.Text>
    </div>
  );
}
