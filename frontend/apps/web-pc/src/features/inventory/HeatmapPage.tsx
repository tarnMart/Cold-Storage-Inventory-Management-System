import { useEffect, useMemo, useRef, useState } from 'react';
import { Card, Col, Descriptions, Drawer, Empty, Row, Segmented, Skeleton, Space, Tag } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { D, TEMP_ZONES } from '@cold/shared-core';
import { api, type List } from '../../api/client';
import type { Room } from '../../api/types';
import { PageHead } from '../../components/PageHead';
import { ZONE_COLOR } from '../../theme';
import { ALARM, LEVEL_COLOR, tempLevel, useIoTRooms } from '../iot/api';
import { t } from '../../i18n';

interface Cell {
  id: number; loc_code: string; loc_type: string; aisle_no: string | null; rack_no: string | null; level_no: number; x: number; y: number; is_locked: boolean;
  lpn_code: string | null; qty: number | null; locked_qty: number | null; weight_kg: string | null; sku_name: string | null; owner_name: string | null;
  batch_no: string | null; age_days: number | null; days_to_expire: number | null; warn_days_before_exp: number | null;
}
type Mode = 'occupy' | 'age' | 'expiry' | 'owner';

const ZONE_FILL: Record<string, string> = { DEEP_FREEZE: '#8b5cf6', FROZEN: '#3b82f6', CHILLED: '#06b6d4', STAGING: '#94a3b8' };
const OWNER_PALETTE = ['#3b82f6', '#10b981', '#f59e0b', '#8b5cf6', '#ef4444', '#06b6d4', '#ec4899'];
const CW = 30, LH = 12, GAP = 4, AISLE_GAP = 26, LEFT = 64, TOP = 26;

// 库龄：0 天 绿 → 30 天 黄 → 60+ 天 红
function ageColor(d: number) {
  const tx = Math.min(1, d / 60);
  const lerp = (a: number[], b: number[], k: number) => a.map((v, i) => Math.round(v + (b[i] - v) * k));
  const [r, g, b] = tx < 0.5 ? lerp([16, 185, 129], [245, 158, 11], tx * 2) : lerp([245, 158, 11], [239, 68, 68], (tx - 0.5) * 2);
  return `rgb(${r},${g},${b})`;
}

export function HeatmapPage() {
  const rooms = useQuery({ queryKey: ['rooms'], queryFn: () => api.get<List<Room>>('/api/v1/master/rooms'), select: (d) => d.items.filter((r) => r.status !== 2) });
  const [roomId, setRoomId] = useState<number>();
  const rid = roomId ?? rooms.data?.[0]?.id;
  const room = rooms.data?.find((r) => r.id === rid);
  const cells = useQuery({ queryKey: ['heatmap', rid], enabled: !!rid, queryFn: () => api.get<List<Cell>>(`/api/v1/bi/room-heatmap/${rid}`), select: (d) => d.items, refetchInterval: 60_000 });
  const [mode, setMode] = useState<Mode>('occupy');
  const live = useIoTRooms().data?.find((r) => r.id === rid);
  const [hover, setHover] = useState<{ c: Cell; x: number; y: number } | null>(null);
  const [picked, setPicked] = useState<Cell | null>(null);

  const data = cells.data ?? [];
  const owners = useMemo(() => [...new Set(data.map((c) => c.owner_name).filter(Boolean))] as string[], [data]);
  const ownerColor = (o: string) => OWNER_PALETTE[owners.indexOf(o) % OWNER_PALETTE.length];
  const maxX = Math.max(0, ...data.map((c) => c.x)), maxY = Math.max(0, ...data.map((c) => c.y)), maxL = Math.max(1, ...data.map((c) => c.level_no));
  const bayH = maxL * (LH + 2);
  const rowY = (y: number) => TOP + y * (bayH + AISLE_GAP);
  const W = LEFT + (maxX + 1) * (CW + GAP) + 20, H = TOP + (maxY + 1) * (bayH + AISLE_GAP);
  // SVG 随容器缩放：标注字号按当前缩放比换算，保证屏幕上不小于 14px
  const svgRef = useRef<SVGSVGElement>(null);
  const [scale, setScale] = useState(2.2);
  useEffect(() => {
    const el = svgRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => { const w = el.getBoundingClientRect().width; if (w) setScale(w / W); });
    ro.observe(el);
    return () => ro.disconnect();
  }, [W, data.length]);
  const fs = (n: number) => Math.max(n, 14 / scale);

  const stats = useMemo(() => {
    const occ = data.filter((c) => c.qty), near = occ.filter((c) => (c.days_to_expire ?? 999) <= (c.warn_days_before_exp ?? 30));
    return { total: data.length, occ: occ.length, locked: data.filter((c) => c.is_locked).length, near: near.length,
      ton: D(occ.reduce((a, c) => a + Number(c.weight_kg ?? 0), 0)).div(1000).toFixed(1), avgAge: occ.length ? Math.round(occ.reduce((a, c) => a + (c.age_days ?? 0), 0) / occ.length) : 0 };
  }, [data]);

  const fill = (c: Cell) => {
    if (!c.qty) return c.is_locked ? 'url(#hatch)' : '#eef2f7';
    switch (mode) {
      case 'age': return ageColor(c.age_days ?? 0);
      case 'expiry': { const w = c.warn_days_before_exp ?? 30, d = c.days_to_expire ?? 999; return d <= w ? '#ef4444' : d <= w * 2 ? '#f59e0b' : '#10b981'; }
      case 'owner': return ownerColor(c.owner_name!);
      default: return ZONE_FILL[room?.temp_zone ?? 'FROZEN'];
    }
  };

  const legend: [string, string][] = mode === 'age' ? [['#10b981', t('0 天')], ['#f59e0b', t('30 天')], ['#ef4444', t('≥60 天')]]
    : mode === 'expiry' ? [['#10b981', t('效期充足')], ['#f59e0b', t('临近预警')], ['#ef4444', t('临期/过期')]]
    : mode === 'owner' ? owners.map((o) => [ownerColor(o), o.replace(/（.*）/, '')]) : [[ZONE_FILL[room?.temp_zone ?? 'FROZEN'], t('已占用')]];

  return (
    <div className="page">
      <PageHead title={t('库位热力图')} sub={t('冷间 2D 平面：行 = 巷道，列 = 货架排，每格自下而上为层；切换着色维度查看占用、库龄、效期与货主分布')} />
      <Card size="small" styles={{ body: { padding: '10px 14px' } }}>
        <Space wrap size={12} style={{ width: '100%', justifyContent: 'space-between' }}>
          <Segmented value={rid} onChange={(v) => { setRoomId(v as number); setPicked(null); }}
            options={(rooms.data ?? []).map((r) => ({ value: r.id, label: <Space size={6}><span style={{ width: 8, height: 8, borderRadius: 4, display: 'inline-block', background: ZONE_FILL[r.temp_zone] }} />{r.room_name}</Space> }))} />
          <Segmented value={mode} onChange={(v) => setMode(v as Mode)} options={[{ label: t('占用'), value: 'occupy' }, { label: t('库龄'), value: 'age' }, { label: t('效期'), value: 'expiry' }, { label: t('货主'), value: 'owner' }]} />
        </Space>
      </Card>
      <Row gutter={12}>
        {[[t('托位总数'), stats.total, ''], [t('已占用'), stats.occ, stats.total ? `${Math.round((stats.occ / stats.total) * 100)}%` : ''], [t('空闲'), stats.total - stats.occ - stats.locked, ''],
          [t('在库吨位'), stats.ton, t('吨')], [t('平均库龄'), stats.avgAge, t('天')], [t('临期托盘'), stats.near, t('托')]].map(([l, v, u]) => (
          <Col span={4} key={l as string}><Card size="small" className="kpi-card"><div style={{ color: '#64748b', fontSize: 14 }}>{l}</div>
            <div className="mono" style={{ fontSize: 22, fontWeight: 700, color: l === t('临期托盘') && Number(v) > 0 ? '#dc2626' : '#0f172a' }}>{v}<span style={{ fontSize: 14, color: '#64748b', marginLeft: 4 }}>{u}</span></div></Card></Col>))}
      </Row>
      <Card size="small" title={room ? <Space>{room.room_name}<Tag color={ZONE_COLOR[room.temp_zone]}>{t(TEMP_ZONES[room.temp_zone as keyof typeof TEMP_ZONES])}</Tag>
        <span style={{ color: '#94a3b8', fontSize: 14, fontWeight: 400 }}>{t('设定')} {Number(room.min_temp_c)} ~ {Number(room.max_temp_c)} ℃</span>
        {live?.temp_c != null && <span className="mono" style={{ fontWeight: 700, color: LEVEL_COLOR[tempLevel(live)] }}>{t('实时')} {Number(live.temp_c).toFixed(1)}℃{live.humidity_pct ? ` · ${Number(live.humidity_pct).toFixed(0)}%RH` : ''}</span>}
        {live?.door_open && <Tag color="orange">{t('门开')}</Tag>}
        {live?.active_types && [...new Set(live.active_types.split(','))].map((tx) => <Tag key={tx} color={ALARM[tx]?.color}>{ALARM[tx]?.label}</Tag>)}</Space> : t('冷间')}
        extra={<Space size={14}>{legend.map(([c, tx]) => <Space size={4} key={tx}><span style={{ width: 12, height: 12, borderRadius: 3, background: c, display: 'inline-block' }} /><span style={{ fontSize: 14 }}>{tx}</span></Space>)}
          <Space size={4}><span style={{ width: 12, height: 12, borderRadius: 3, background: '#eef2f7', display: 'inline-block', border: '1px solid #dbe2ec' }} /><span style={{ fontSize: 14 }}>{t('空位')}</span></Space>
          <Space size={4}><span style={{ width: 12, height: 12, borderRadius: 3, border: '2px solid #f59e0b', display: 'inline-block' }} /><span style={{ fontSize: 14 }}>{t('拆零位')}</span></Space></Space>}>
        {cells.isLoading ? <Skeleton active /> : !data.length ? <Empty description={t('该冷间尚未生成库位')} /> : (
          <div style={{ overflowX: 'auto', position: 'relative' }} onMouseLeave={() => setHover(null)}>
            <svg ref={svgRef} viewBox={`0 0 ${W} ${H}`} style={{ display: 'block', margin: '0 auto', width: '100%', maxWidth: W * 2.2, maxHeight: 'calc(100vh - 330px)', minHeight: 240 }}>
              <defs>
                <pattern id="hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)"><rect width="6" height="6" fill="#fee2e2" /><line x1="0" y1="0" x2="0" y2="6" stroke="#ef4444" strokeWidth="2" /></pattern>
                <filter id="glow"><feDropShadow dx="0" dy="0" stdDeviation="2.5" floodColor="#1062d6" floodOpacity=".6" /></filter>
              </defs>
              {Array.from({ length: maxX + 1 }, (_, x) => <text key={x} x={LEFT + x * (CW + GAP) + CW / 2} y={14} fontSize={fs(10)} fill="#94a3b8" textAnchor="middle">R{String(x + 1).padStart(2, '0')}</text>)}
              {Array.from({ length: maxY + 1 }, (_, y) => (
                <g key={y}>
                  <text x={8} y={rowY(y) + bayH / 2 + 4} fontSize={fs(12)} fontWeight={600} fill="#475569">A{String(y + 1).padStart(2, '0')}</text>
                  <line x1={LEFT - 6} x2={W - 10} y1={rowY(y) + bayH + AISLE_GAP / 2 - 2} y2={rowY(y) + bayH + AISLE_GAP / 2 - 2} stroke="#cbd5e1" strokeDasharray="4 4" />
                  <text x={W - 12} y={rowY(y) + bayH + AISLE_GAP / 2 - 6} fontSize={fs(9)} fill="#cbd5e1" textAnchor="end">{t('叉车通道 →')}</text>
                </g>))}
              {data.map((c) => {
                const x = LEFT + c.x * (CW + GAP), y = rowY(c.y) + (maxL - c.level_no) * (LH + 2);
                const sel = picked?.id === c.id;
                return (
                  <rect key={c.id} x={x} y={y} width={CW} height={LH} rx={3} fill={fill(c)} style={{ cursor: 'pointer', transition: 'fill .3s' }}
                    stroke={sel ? '#1062d6' : c.loc_type === 'PICK_FACE' ? '#f59e0b' : 'rgba(15,23,42,.06)'} strokeWidth={sel ? 2.5 : c.loc_type === 'PICK_FACE' ? 1.5 : 1}
                    filter={sel ? 'url(#glow)' : undefined} opacity={hover && hover.c.id !== c.id ? 0.88 : 1}
                    onMouseMove={(e) => { const r = (e.currentTarget.ownerSVGElement!.parentElement as HTMLElement).getBoundingClientRect(); setHover({ c, x: e.clientX - r.left, y: e.clientY - r.top }); }}
                    onClick={() => setPicked(c)} />);
              })}
            </svg>
            {hover && (
              <div style={{ position: 'absolute', left: hover.x + 14, top: hover.y + 10, pointerEvents: 'none', background: 'rgba(15,23,42,.92)', color: '#e2e8f0', padding: '8px 10px', borderRadius: 8, fontSize: 14, boxShadow: '0 8px 24px rgba(0,0,0,.2)', whiteSpace: 'nowrap', zIndex: 5 }}>
                <div className="mono" style={{ fontWeight: 600 }}>{hover.c.loc_code}{hover.c.loc_type === 'PICK_FACE' && t(' · 拆零位')}{hover.c.is_locked && t(' · 锁定')}</div>
                {hover.c.qty ? <>
                  <div>{hover.c.sku_name}</div>
                  <div style={{ color: '#94a3b8' }}>{hover.c.qty} {t('件 ·')} {D(hover.c.weight_kg ?? 0).toFixed(1)} {t('kg · 库龄')} {hover.c.age_days} {t('天 · 剩余效期')} {hover.c.days_to_expire} {t('天')}</div>
                </> : <div style={{ color: '#94a3b8' }}>{t('空位')}</div>}
              </div>)}
          </div>)}
      </Card>
      <Drawer title={picked?.loc_code} open={!!picked} onClose={() => setPicked(null)} width={380} mask={false}>
        {picked && (picked.qty ? (
          <Descriptions column={1} size="small" bordered>
            <Descriptions.Item label={t('商品')}>{picked.sku_name}</Descriptions.Item>
            <Descriptions.Item label={t('货主')}>{picked.owner_name}</Descriptions.Item>
            <Descriptions.Item label={t('批次')}><span className="mono">{picked.batch_no}</span></Descriptions.Item>
            <Descriptions.Item label={t('托盘 LPN')}><span className="mono">{picked.lpn_code}</span></Descriptions.Item>
            <Descriptions.Item label={t('件数 / 实重')}>{picked.qty} {t('件 /')} {D(picked.weight_kg ?? 0).toFixed(1)} kg{picked.locked_qty ? <Tag color="blue" style={{ marginLeft: 6 }}>{t('锁定')} {picked.locked_qty}</Tag> : null}</Descriptions.Item>
            <Descriptions.Item label={t('库龄')}>{picked.age_days} {t('天')}</Descriptions.Item>
            <Descriptions.Item label={t('剩余效期')}><Tag color={(picked.days_to_expire ?? 999) <= (picked.warn_days_before_exp ?? 30) ? 'red' : 'green'}>{picked.days_to_expire} {t('天')}</Tag></Descriptions.Item>
            <Descriptions.Item label={t('位置')}>{t('巷道')} {picked.aisle_no} {t('· 排')} {picked.rack_no} {t('· 第')} {picked.level_no} {t('层')}</Descriptions.Item>
          </Descriptions>
        ) : <Empty description={picked.is_locked ? t('库位已锁定（盘点/维修）') : t('空位，可上架')} />)}
      </Drawer>
    </div>
  );
}
