import { useEffect, useMemo, useState } from 'react';
import { Col, Empty, Row, Skeleton } from 'antd';
import { AlertOutlined, ArrowDownOutlined, ArrowUpOutlined, DatabaseOutlined, ThunderboltOutlined, AppstoreOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { D, TEMP_ZONES, TX_TYPES } from '@cold/shared-core';
import { api } from '../../api/client';
import { CountUp } from '../../components/CountUp';
import { EChart, echarts, type EOption } from '../../components/EChart';
import './bigscreen.css';
import { t } from '../../i18n';

interface Overview {
  stock: { qty: number; weight_kg: string; batches: number; near_expiry_batches: number };
  today: { inbound_kg: string; outbound_kg: string; shrink_kg: string; manual: number; weighings: number };
  rooms: { id: number; room_code: string; room_name: string; temp_zone: string; min_temp_c: string; max_temp_c: string; max_pallets: number; pallets: number; weight_kg: string }[];
  recent: { tx_type: string; ref_order_no: string; lpn_code: string; change_qty: number; change_weight_kg: string; weight_source: string; sku_name: string; operated_at: string }[];
  trend: { day: string; inbound_kg: string; outbound_kg: string; stock_kg: string; elec: string }[];
  by_zone: { temp_zone: string; weight_kg: string }[];
  by_owner: { owner_name: string; is_self_operated: boolean; weight_kg: string; pallets: number }[];
  near_expiry: { sku_name: string; batch_no: string; owner_name: string; days_left: number; qty: number; weight_kg: string }[];
}

const ton = (kg: string | number) => D(kg).div(1000).toNumber();
const C = { cyan: '#22d3ee', blue: '#3b82f6', violet: '#a78bfa', green: '#34d399', amber: '#fbbf24', red: '#f87171', text: '#94a3b8', line: 'rgba(148,163,184,.12)' };
const ZONE_C: Record<string, string> = { DEEP_FREEZE: '#a78bfa', FROZEN: '#3b82f6', CHILLED: '#22d3ee', STAGING: '#64748b' };
const axis = { axisLine: { lineStyle: { color: C.line } }, axisLabel: { color: C.text, fontSize: 14 }, splitLine: { lineStyle: { color: C.line } }, axisTick: { show: false } };
const tooltip = { trigger: 'axis', backgroundColor: 'rgba(8,20,40,.92)', borderColor: 'rgba(34,211,238,.35)', textStyle: { color: '#e2e8f0' } };
const grad = (a: string, b: string, h = false) => new echarts.graphic.LinearGradient(0, 0, h ? 1 : 0, h ? 0 : 1, [{ offset: 0, color: a }, { offset: 1, color: b }]);

function Panel({ title, extra, children, className = '' }: { title: string; extra?: React.ReactNode; children: React.ReactNode; className?: string }) {
  return (
    <div className={`bs-panel ${className}`}>
      <div className="bs-panel-head"><span className="bs-title">{title}</span>{extra}</div>
      <div className="bs-panel-body">{children}</div>
    </div>
  );
}

function Kpi({ icon, color, label, value, decimals = 0, unit, foot, delay }: { icon: React.ReactNode; color: string; label: string; value: number; decimals?: number; unit: string; foot?: React.ReactNode; delay: number }) {
  return (
    <div className="bs-kpi" style={{ ['--c' as string]: color, animationDelay: `${delay}ms` }}>
      <div className="bs-kpi-icon">{icon}</div>
      <div className="bs-kpi-label">{label}</div>
      <div className="bs-kpi-value"><CountUp value={value} decimals={decimals} /><small>{unit}</small></div>
      <div className="bs-kpi-foot">{foot}</div>
    </div>
  );
}

export function Dashboard() {
  const { data } = useQuery({ queryKey: ['overview'], queryFn: () => api.get<{ items: Overview }>('/api/v1/bi/overview'), select: (d) => d.items, refetchInterval: 30_000 });
  const [now, setNow] = useState(dayjs());
  useEffect(() => { const tx = setInterval(() => setNow(dayjs()), 1000); return () => clearInterval(tx); }, []);

  const totals = useMemo(() => {
    if (!data) return null;
    const pallets = data.rooms.reduce((a, r) => a + Number(r.pallets), 0);
    const cap = data.rooms.reduce((a, r) => a + r.max_pallets, 0);
    const last7 = data.trend.slice(-7), prev7 = data.trend.slice(-14, -7);
    const sum = (rows: Overview['trend'], k: 'inbound_kg' | 'outbound_kg') => rows.reduce((a, r) => a + ton(r[k]), 0);
    return { pallets, cap, occ: cap ? (pallets / cap) * 100 : 0, in7: sum(last7, 'inbound_kg'), inPrev: sum(prev7, 'inbound_kg'), out7: sum(last7, 'outbound_kg'), outPrev: sum(prev7, 'outbound_kg') };
  }, [data]);

  const trendOpt = useMemo<EOption>(() => !data ? {} : ({
    tooltip, legend: { top: 0, left: 'center', textStyle: { color: C.text }, itemWidth: 12, itemHeight: 8 },
    grid: { left: 44, right: 50, top: 34, bottom: 24 },
    xAxis: { type: 'category', data: data.trend.map((tx) => tx.day), ...axis, splitLine: { show: false } },
    yAxis: [{ type: 'value', name: t('吞吐 吨'), nameTextStyle: { color: C.text }, ...axis }, { type: 'value', name: t('在库 吨'), nameTextStyle: { color: C.text }, ...axis, splitLine: { show: false } }],
    series: [
      { name: t('入库'), type: 'bar', barWidth: 7, data: data.trend.map((tx) => +ton(tx.inbound_kg).toFixed(1)), itemStyle: { borderRadius: [4, 4, 0, 0], color: grad(C.cyan, 'rgba(34,211,238,.15)') } },
      { name: t('出库'), type: 'bar', barWidth: 7, data: data.trend.map((tx) => +ton(tx.outbound_kg).toFixed(1)), itemStyle: { borderRadius: [4, 4, 0, 0], color: grad(C.violet, 'rgba(167,139,250,.15)') } },
      { name: t('日终在库'), type: 'line', yAxisIndex: 1, smooth: true, symbol: 'none', data: data.trend.map((tx) => +ton(tx.stock_kg).toFixed(1)),
        lineStyle: { width: 3, color: C.amber, shadowColor: 'rgba(251,191,36,.6)', shadowBlur: 12 }, areaStyle: { color: grad('rgba(251,191,36,.28)', 'rgba(251,191,36,0)') } },
    ],
  }), [data]);

  const gaugeOpt = useMemo<EOption>(() => !totals ? {} : ({
    series: [{ type: 'gauge', startAngle: 220, endAngle: -40, min: 0, max: 100, radius: '92%', center: ['50%', '56%'],
      progress: { show: true, width: 14, roundCap: true, itemStyle: { color: grad(C.cyan, totals.occ > 85 ? C.red : C.blue, true), shadowColor: 'rgba(34,211,238,.6)', shadowBlur: 14 } },
      axisLine: { roundCap: true, lineStyle: { width: 14, color: [[1, 'rgba(148,163,184,.12)']] } }, axisTick: { show: false }, splitLine: { show: false }, axisLabel: { show: false }, pointer: { show: false },
      title: { offsetCenter: [0, '38%'], color: C.text, fontSize: 14 },
      detail: { offsetCenter: [0, '0%'], valueAnimation: true, formatter: '{value}%', color: '#f1f5f9', fontSize: 34, fontWeight: 700 },
      data: [{ value: +totals.occ.toFixed(1), name: t('{0} / {1} 托位', [totals.pallets, totals.cap]) }] }],
  }), [totals]);

  const zoneOpt = useMemo<EOption>(() => !data ? {} : ({
    tooltip: { ...tooltip, trigger: 'item', formatter: t('{b}<br/>{c} 吨 ({d}%)') },
    series: [{ type: 'pie', radius: ['58%', '80%'], center: ['50%', '50%'], padAngle: 3, itemStyle: { borderRadius: 6 },
      label: { color: '#cbd5e1', formatter: '{b}\n{d}%', fontSize: 14 }, labelLine: { lineStyle: { color: C.line } },
      data: data.by_zone.map((z) => ({ name: t((TEMP_ZONES[z.temp_zone as keyof typeof TEMP_ZONES] ?? z.temp_zone).split(' ')[0]), value: +ton(z.weight_kg).toFixed(1),
        itemStyle: { color: ZONE_C[z.temp_zone], shadowColor: ZONE_C[z.temp_zone], shadowBlur: 10 } })) }],
  }), [data]);

  const roomOpt = useMemo<EOption>(() => !data ? {} : ({
    tooltip: { ...tooltip, formatter: (p: { name: string; value: number }[]) => `${p[0].name}<br/>${t('占用')} ${p[0].value}%` },
    grid: { left: 86, right: 40, top: 6, bottom: 6 },
    xAxis: { type: 'value', max: 100, show: false }, yAxis: { type: 'category', data: data.rooms.map((r) => r.room_name), ...axis, axisLine: { show: false } },
    series: [
      { type: 'bar', barWidth: 12, z: 1, silent: true, data: data.rooms.map(() => 100), barGap: '-100%', itemStyle: { color: 'rgba(148,163,184,.08)', borderRadius: 6 } },
      { type: 'bar', barWidth: 12, z: 2, data: data.rooms.map((r) => { const v = r.max_pallets ? Math.round((r.pallets / r.max_pallets) * 100) : 0;
          return { value: v, itemStyle: { borderRadius: 6, color: grad(ZONE_C[r.temp_zone] ?? C.blue, v > 90 ? C.red : '#e0f2fe', true), shadowColor: ZONE_C[r.temp_zone], shadowBlur: 8 } }; }),
        label: { show: true, position: 'right', color: '#e2e8f0', formatter: '{c}%', fontSize: 14 } },
    ],
  }), [data]);

  const ownerOpt = useMemo<EOption>(() => !data ? {} : ({
    tooltip: { ...tooltip, trigger: 'item', formatter: t('{b}<br/>{c} 吨') },
    series: [{ type: 'pie', roseType: 'radius', radius: ['22%', '78%'], center: ['50%', '52%'], itemStyle: { borderRadius: 6 },
      label: { color: '#cbd5e1', fontSize: 14, formatter: '{b}' }, labelLine: { lineStyle: { color: C.line } },
      data: data.by_owner.map((o, i) => ({ name: o.owner_name.replace(/（.*）/, ''), value: +ton(o.weight_kg).toFixed(1), itemStyle: { color: [C.blue, C.cyan, C.violet, C.green, C.amber][i % 5] } })) }],
  }), [data]);

  const elecOpt = useMemo<EOption>(() => !data ? {} : ({
    tooltip, grid: { left: 44, right: 12, top: 14, bottom: 22 },
    xAxis: { type: 'category', data: data.trend.map((tx) => tx.day), ...axis, splitLine: { show: false } }, yAxis: { type: 'value', ...axis },
    series: [{ type: 'line', smooth: true, symbol: 'none', data: data.trend.map((tx) => +D(tx.elec).toFixed(0)),
      lineStyle: { width: 2, color: C.green, shadowColor: 'rgba(52,211,153,.6)', shadowBlur: 10 }, areaStyle: { color: grad('rgba(52,211,153,.3)', 'rgba(52,211,153,0)') } }],
  }), [data]);

  const pct = (a: number, b: number) => (b ? ((a - b) / b) * 100 : 0);
  const Delta = ({ v }: { v: number }) => <span className={v >= 0 ? 'up' : 'down'}>{v >= 0 ? <ArrowUpOutlined /> : <ArrowDownOutlined />} {Math.abs(v).toFixed(1)}%</span>;
  const manualPct = data && data.today.weighings ? (data.today.manual / data.today.weighings) * 100 : 0;
  const elecMonth = data ? data.trend.reduce((a, tx) => a + D(tx.elec).toNumber(), 0) : 0;

  return (
    <div className="bigscreen">
      <div className="bs-top">
        <div>
          <div className="bs-h1">{t('经营驾驶舱')}</div>
          <div className="bs-sub">{t('冷链智控 · 实时库存 / 吞吐 / 能耗 / 风险一屏总览')}</div>
        </div>
        <div className="bs-clock"><span className="dot" />{t('实时 · 每 30 秒刷新')}<b className="mono">{now.format('YYYY-MM-DD HH:mm:ss')}</b></div>
      </div>

      {!data || !totals ? <Skeleton active paragraph={{ rows: 12 }} /> : (<>
        <div className="bs-kpis">
          <Kpi delay={0} icon={<DatabaseOutlined />} color={C.cyan} label={t('在库总量')} value={ton(data.stock.weight_kg)} decimals={1} unit={t('吨')} foot={t('{0} 件 · {1} 批次', [data.stock.qty.toLocaleString(), data.stock.batches])} />
          <Kpi delay={80} icon={<ArrowDownOutlined />} color={C.blue} label={t('近 7 日入库')} value={totals.in7} decimals={1} unit={t('吨')} foot={<>{t('环比')} <Delta v={pct(totals.in7, totals.inPrev)} /></>} />
          <Kpi delay={160} icon={<ArrowUpOutlined />} color={C.violet} label={t('近 7 日出库')} value={totals.out7} decimals={1} unit={t('吨')} foot={<>{t('环比')} <Delta v={pct(totals.out7, totals.outPrev)} /></>} />
          <Kpi delay={240} icon={<AppstoreOutlined />} color={totals.occ > 85 ? C.red : C.green} label={t('库位占用')} value={totals.occ} decimals={1} unit="%" foot={t('{0} / {1} 托位', [totals.pallets, totals.cap])} />
          <Kpi delay={320} icon={<AlertOutlined />} color={data.stock.near_expiry_batches ? C.red : C.green} label={t('临期批次')} value={data.stock.near_expiry_batches} unit={t('个')}
            foot={<>{t('今日改磅')} <b style={{ color: manualPct > 5 ? C.red : C.green }}>{manualPct.toFixed(1)}%</b></>} />
        </div>

        <Row gutter={[14, 14]}>
          <Col xs={24} xl={16}><Panel title={t('近 30 日吞吐与在库趋势')}><EChart option={trendOpt} height={300} /></Panel></Col>
          <Col xs={24} xl={8}>
            <Panel title={t('总库容利用率')}><EChart option={gaugeOpt} height={300} /></Panel>
          </Col>
          <Col xs={24} xl={8}><Panel title={t('冷间满载率')}><EChart option={roomOpt} height={240} /></Panel></Col>
          <Col xs={24} xl={8}><Panel title={t('温区货量分布')}><EChart option={zoneOpt} height={240} /></Panel></Col>
          <Col xs={24} xl={8}><Panel title={t('货主货量结构')}><EChart option={ownerOpt} height={240} /></Panel></Col>
          <Col xs={24} xl={8}>
            <Panel title={t('临期预警榜')} extra={<span className="bs-badge red">{data.stock.near_expiry_batches} {t('批')}</span>}>
              <div className="bs-list">
                {data.near_expiry.length ? data.near_expiry.map((n) => (
                  <div className="bs-row" key={n.batch_no}>
                    <span className={`bs-days ${n.days_left <= 7 ? 'red' : 'amber'}`}>{n.days_left < 0 ? t('过期') : t('{0}天', [n.days_left])}</span>
                    <div className="bs-row-main"><b>{n.sku_name}</b><small>{n.owner_name} · {n.batch_no}</small></div>
                    <span className="mono">{D(n.weight_kg).div(1000).toFixed(2)} t</span>
                  </div>)) : <Empty description={<span style={{ color: C.text }}>{t('暂无临期')}</span>} />}
              </div>
            </Panel>
          </Col>
          <Col xs={24} xl={8}>
            <Panel title={t('实时库存动态')} extra={<span className="bs-badge"><span className="dot" />LIVE</span>}>
              <div className="bs-list">
                {data.recent.map((r, i) => {
                  const out = D(r.change_weight_kg).isNegative(), move = r.tx_type === 'MOVE';
                  const color = move ? C.text : r.tx_type === 'SHRINKAGE_AUTO' ? C.amber : out ? C.violet : C.cyan;
                  return (
                    <div className="bs-row" key={i} style={{ animationDelay: `${i * 60}ms` }}>
                      <span className="bs-tag" style={{ color, borderColor: color }}>{t(TX_TYPES[r.tx_type as keyof typeof TX_TYPES] ?? r.tx_type)}</span>
                      <div className="bs-row-main"><b>{r.sku_name}{r.weight_source === 'MANUAL_INPUT' && <em>{t('手输')}</em>}</b><small>{r.lpn_code} · {dayjs(r.operated_at).format('MM-DD HH:mm')}</small></div>
                      <span className="mono" style={{ color }}>{move ? '' : out ? '−' : '+'}{D(r.change_weight_kg).abs().toFixed(1)} kg</span>
                    </div>);
                })}
              </div>
            </Panel>
          </Col>
          <Col xs={24} xl={8}>
            <Panel title={t('制冷电费（近 30 日）')} extra={<span className="bs-badge green"><ThunderboltOutlined /> ¥{Math.round(elecMonth).toLocaleString()}</span>}>
              <EChart option={elecOpt} height={240} />
            </Panel>
          </Col>
        </Row>
      </>)}
    </div>
  );
}
