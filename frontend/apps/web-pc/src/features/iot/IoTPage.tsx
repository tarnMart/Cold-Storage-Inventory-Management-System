import { useMemo, useState } from 'react';
import { Alert, App, Badge, Button, Card, Col, Empty, Form, Input, Modal, Row, Segmented, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { AlertOutlined, CheckCircleOutlined, ClockCircleOutlined, DisconnectOutlined, ThunderboltOutlined, WifiOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { TEMP_ZONES } from '@cold/shared-core';
import { api, can, type List } from '../../api/client';
import { PageHead } from '../../components/PageHead';
import { EChart, echarts, type EOption } from '../../components/EChart';
import { ZONE_COLOR } from '../../theme';
import { ALARM, LEVEL_COLOR, tempLevel, useActiveAlarms, useIoTRooms, type Alarm, type IoTRoom } from './api';
import './iot.css';
import { t } from '../../i18n';

interface Pt { t: string; avg_c: string; min_c: string; max_c: string; humidity: string | null; door: boolean }
interface Impact { opened_at: string; open_minutes: number; start_temp_c: string; peak_temp_c: string; rise_c: string; recovery_min: number | null }
interface Energy { day: string; room_id: number; room_name: string; temp_zone: string; ton: string; kwh: string; amount: string; kwh_per_ton: string | null; metered: boolean }
interface Tariff { hour_start: number; hour_end: number; band: string; price: string }

// 电价条宽 300px：时段够宽才写字（按文字实际宽度估算），否则只靠悬浮提示
const TARIFF_W = 300;
const fitsLabel = (hours: number, label: string) => (hours * TARIFF_W) / 24 >= [...label].reduce((w, ch) => w + (ch.charCodeAt(0) > 255 ? 15 : 8.5), 8);
const BAND: Record<string, { label: string; color: string }> = { PEAK: { label: t('峰'), color: '#ef4444' }, FLAT: { label: t('平'), color: '#f59e0b' }, VALLEY: { label: t('谷'), color: '#10b981' } };
const ROOM_PALETTE = ['#1062d6', '#06b6d4', '#8b5cf6', '#f59e0b', '#10b981', '#ef4444'];
const fmtDur = (m: number) => (m >= 60 ? t('{0} 小时 {1} 分', [Math.floor(m / 60), m % 60]) : t('{0} 分钟', [m]));

function RoomCard({ r, active, onClick }: { r: IoTRoom; active: boolean; onClick: () => void }) {
  const lv = tempLevel(r);
  const online = r.online ?? false;
  return (
    <div className={`iot-room ${active ? 'active' : ''} lv-${lv}`} onClick={onClick}>
      <div className="iot-room-head">
        <Space size={6}><span className="zone-dot" style={{ background: ZONE_COLOR[r.temp_zone] }} /><b style={{ whiteSpace: 'nowrap' }}>{r.room_name}</b>
          <Tag bordered={false} color={ZONE_COLOR[r.temp_zone]} style={{ marginInlineEnd: 0 }}>{t(TEMP_ZONES[r.temp_zone as keyof typeof TEMP_ZONES])}</Tag></Space>
        <Tooltip title={r.last_seen_at ? t('最新读数 {0}', [dayjs(r.last_seen_at).format('MM-DD HH:mm:ss')]) : t('未接入探头')}>
          <span className={`iot-online ${online ? 'on' : 'off'}`}>{online ? <WifiOutlined /> : <DisconnectOutlined />}{online ? t('在线') : r.sensor_code ? t('离线') : t('未接入')}</span>
        </Tooltip>
      </div>
      <div className="iot-temp" style={{ color: LEVEL_COLOR[lv] }}>
        {r.temp_c != null ? Number(r.temp_c).toFixed(1) : '--'}<span>℃</span>
        {r.door_open && <Tag color="orange" className="iot-door">{t('门开')}</Tag>}
      </div>
      <div className="iot-range">{t('设定')} {Number(r.min_temp_c)} ~ {Number(r.max_temp_c)} {t('℃ · 超限')} {Number(r.alarm_tolerance_c)}{t('℃ 持续')} {r.alarm_sustain_min} {t('分告警')}</div>
      <div className="iot-stats">
        <div><label>{t('湿度')}</label><b>{r.humidity_pct ?? '--'}<i>%</i></b></div>
        <div><label>{t('24h 最低/最高')}</label><b>{r.min_24h ?? '--'} / {r.max_24h ?? '--'}</b></div>
        <div><label>{t('24h 开门')}</label><b>{r.door_min_24h ?? 0}<i>{t('分')}</i></b></div>
      </div>
      {r.active_types && <div className="iot-alarms">{[...new Set(r.active_types.split(','))].map((tx) => <Tag key={tx} color={ALARM[tx]?.color} icon={<AlertOutlined />}>{ALARM[tx]?.label}</Tag>)}</div>}
    </div>
  );
}

export function IoTPage() {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const canAck = can('iot.ack');
  const rooms = useIoTRooms();
  const active = useActiveAlarms();
  const [roomId, setRoomId] = useState<number>();
  const rid = roomId ?? rooms.data?.[0]?.id;
  const room = rooms.data?.find((r) => r.id === rid);
  const [hours, setHours] = useState(24);
  const series = useQuery({ queryKey: ['iot-series', rid, hours], enabled: !!rid, refetchInterval: 60_000,
    queryFn: () => api.get<List<Pt>>(`/api/v1/iot/series?room_id=${rid}&hours=${hours}`), select: (d) => d.items });
  const [alarmMode, setAlarmMode] = useState<'active' | 'all'>('active');
  const history = useQuery({ queryKey: ['iot-alarms', 'all'], enabled: alarmMode === 'all', queryFn: () => api.get<List<Alarm>>('/api/v1/iot/alarms?days=90'), select: (d) => d.items });
  const impacts = useQuery({ queryKey: ['iot-door', rid], enabled: !!rid, queryFn: () => api.get<List<Impact>>(`/api/v1/iot/door-impact?room_id=${rid}&days=7`), select: (d) => d.items });
  const energy = useQuery({ queryKey: ['iot-energy'], queryFn: () => api.get<List<Energy>>('/api/v1/iot/energy?days=30'), select: (d) => d.items });
  const tariff = useQuery({ queryKey: ['iot-tariff'], queryFn: () => api.get<List<Tariff>>('/api/v1/iot/tariff'), select: (d) => d.items, staleTime: Infinity });

  const [acking, setAcking] = useState<Alarm | null>(null);
  const [form] = Form.useForm();
  const ack = useMutation({
    mutationFn: (b: object) => api.post('/api/v1/iot/alarm/ack', b),
    onSuccess: () => { message.success(t('告警已确认')); setAcking(null); qc.invalidateQueries({ queryKey: ['iot-alarms'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });

  const openAlarms = (active.data ?? []).filter((a) => !a.ended_at);
  const unacked = (active.data ?? []).filter((a) => !a.acked_at);

  const tempChart = useMemo<EOption>(() => {
    const pts = series.data ?? [];
    if (!room) return {};
    const lo = Number(room.min_temp_c), hi = Number(room.max_temp_c), tol = Number(room.alarm_tolerance_c);
    // 开门区段 → 背景色块
    const doors: [object, object][] = [];
    let s: string | null = null;
    if (hours <= 48) pts.forEach((p, i) => { // 长周期按小时分桶，开门块会铺满整图，只在 48 小时内显示
      if (p.door && s === null) s = p.t;
      if ((!p.door || i === pts.length - 1) && s !== null) { doors.push([{ xAxis: s }, { xAxis: p.t }]); s = null; }
    });
    const vals = pts.flatMap((p) => [Number(p.min_c), Number(p.max_c)]);
    return {
      tooltip: { trigger: 'axis', valueFormatter: (v: number) => (v == null ? '-' : `${v}`) },
      legend: { top: 0, right: 48, data: [t('平均温度'), t('区间最高'), t('湿度')] },
      grid: { left: 44, right: 44, top: 30, bottom: 26 },
      xAxis: { type: 'time', axisLabel: { color: '#64748b', formatter: hours > 48 ? '{MM}-{dd}' : '{HH}:{mm}' } },
      yAxis: [
        { type: 'value', name: '℃', min: Math.floor(Math.min(lo - tol - 1, ...vals)), max: Math.ceil(Math.max(hi + tol + 1, ...vals)), splitLine: { lineStyle: { color: '#eef2f7' } } },
        { type: 'value', name: '%', min: 40, max: 100, splitLine: { show: false } },
      ],
      series: [
        { name: t('平均温度'), type: 'line', showSymbol: false, smooth: true, data: pts.map((p) => [p.t, Number(p.avg_c)]), lineStyle: { width: 2.2, color: '#1062d6' },
          areaStyle: { origin: 'start', color: new echarts.graphic.LinearGradient(0, 0, 0, 1, [{ offset: 0, color: 'rgba(16,98,214,.22)' }, { offset: 1, color: 'rgba(16,98,214,0)' }]) }, // 负温度：填充到坐标轴底部而不是 0℃
          itemStyle: { color: '#1062d6' },
          markArea: { silent: true, data: [[{ yAxis: lo, itemStyle: { color: 'rgba(22,163,74,.07)' } }, { yAxis: hi }], ...doors.map(([a, b]) => [{ ...a, itemStyle: { color: 'rgba(245,158,11,.16)' } }, b])] },
          markLine: { silent: true, symbol: 'none', label: { formatter: '{b} {c}℃', color: '#dc2626', fontSize: 14, position: 'insideEndTop' }, lineStyle: { color: '#dc2626', type: 'dashed' },
            data: [{ name: t('超温阈值'), yAxis: hi + tol }, { name: t('低温阈值'), yAxis: lo - tol }] } },
        { name: t('区间最高'), type: 'line', showSymbol: false, data: pts.map((p) => [p.t, Number(p.max_c)]), lineStyle: { width: 1, color: '#f97316', opacity: .6 }, itemStyle: { color: '#f97316' } },
        { name: t('湿度'), type: 'line', yAxisIndex: 1, showSymbol: false, data: pts.map((p) => [p.t, p.humidity == null ? null : Number(p.humidity)]), lineStyle: { width: 1, color: '#94a3b8', type: 'dotted' }, itemStyle: { color: '#94a3b8' } },
      ],
    };
  }, [series.data, room, hours]);

  const imp = impacts.data ?? [];
  const impStats = useMemo(() => {
    const rec = imp.filter((i) => i.recovery_min != null);
    const avg = (xs: number[]) => (xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : 0);
    return { n: imp.length, rise: avg(imp.map((i) => Number(i.rise_c))), maxRise: Math.max(0, ...imp.map((i) => Number(i.rise_c))),
      rec: avg(rec.map((i) => i.recovery_min!)), mins: imp.reduce((a, i) => a + i.open_minutes, 0) };
  }, [imp]);
  const impChart = useMemo<EOption>(() => ({
    tooltip: { formatter: (p: { data: number[] }) => `${t('开门')} ${p.data[0]} ${t('分钟')}<br/>${t('温升')} ${p.data[1]}℃<br/>${t('恢复')} ${p.data[2] ?? t('未恢复')} ${t('分钟')}` },
    grid: { left: 40, right: 16, top: 16, bottom: 30 },
    xAxis: { type: 'value', name: t('开门分钟'), nameLocation: 'middle', nameGap: 22, splitLine: { show: false } },
    yAxis: { type: 'value', name: t('温升℃'), splitLine: { lineStyle: { color: '#eef2f7' } } },
    series: [{ type: 'scatter', symbolSize: (d: number[]) => 8 + Math.min(16, (d[2] ?? 30) / 3),
      data: imp.map((i) => [Math.round(i.open_minutes), Number(i.rise_c), i.recovery_min == null ? null : Math.round(i.recovery_min)]),
      itemStyle: { color: (p: { data: number[] }) => (p.data[1] > 5 ? '#ef4444' : p.data[1] > 3 ? '#f59e0b' : '#1062d6'), opacity: .75 } }],
  }), [imp]);

  const en = energy.data ?? [];
  const energyChart = useMemo<EOption>(() => {
    const names = [...new Set(en.map((e) => e.room_name))];
    const days = [...new Set(en.map((e) => e.day))];
    return {
      tooltip: { trigger: 'axis', valueFormatter: (v: number) => (v == null ? '-' : t('{0} kWh/吨·日', [v])) },
      legend: { top: 0, data: names },
      grid: { left: 44, right: 16, top: 30, bottom: 26 },
      xAxis: { type: 'category', data: days.map((d) => d.slice(5)), axisLabel: { color: '#64748b' } },
      yAxis: { type: 'value', name: t('kWh/吨·日'), splitLine: { lineStyle: { color: '#eef2f7' } } },
      series: names.map((n, i) => ({ name: n, type: 'line', smooth: true, showSymbol: false, lineStyle: { width: 2 }, itemStyle: { color: ROOM_PALETTE[i % ROOM_PALETTE.length] },
        data: days.map((d) => { const x = en.find((e) => e.day === d && e.room_name === n); return x?.kwh_per_ton ? Number(x.kwh_per_ton) : null; }) })),
    };
  }, [en]);
  const energySum = useMemo(() => {
    const m = new Map<string, { room: string; zone: string; kwh: number; amount: number; tonDays: number; days: number; metered: boolean }>();
    en.forEach((e) => {
      const x = m.get(e.room_name) ?? { room: e.room_name, zone: e.temp_zone, kwh: 0, amount: 0, tonDays: 0, days: 0, metered: e.metered };
      x.kwh += Number(e.kwh); x.amount += Number(e.amount); x.tonDays += Number(e.ton); x.days++; m.set(e.room_name, x);
    });
    return [...m.values()];
  }, [en]);

  const alarmRows = alarmMode === 'active' ? active.data ?? [] : history.data ?? [];
  return (
    <div className="page">
      <PageHead title={t('温控与能耗')} sub={t('冷间温湿度、门磁与智能电表实时监测；超出设定区间 + 容差且持续达到设定时长才告警，过滤开门瞬时温升')}
        extra={<Space>{tariff.data?.length ? <span className="tariff">{tariff.data.map((tx) => (
          <Tooltip key={tx.hour_start} title={`${tx.hour_start}:00 - ${tx.hour_end}:00 · ¥${Number(tx.price).toFixed(2)}/kWh`}>
            <span style={{ flex: tx.hour_end - tx.hour_start, background: BAND[tx.band].color }}>{fitsLabel(tx.hour_end - tx.hour_start, BAND[tx.band].label) ? BAND[tx.band].label : ''}</span>
          </Tooltip>))}</span> : null}<span style={{ fontSize: 14, color: '#64748b', whiteSpace: 'nowrap' }}>{t('峰谷分时电价')}</span></Space>} />
      {openAlarms.length > 0 && (
        <Alert type="error" showIcon icon={<AlertOutlined />} className="iot-banner"
          message={t('{0} 条告警进行中', [openAlarms.length])}
          description={openAlarms.map((a) => t('{0} {1}（{2} 起，已 {3}{4}）', [a.room_name, ALARM[a.alarm_type]?.label, dayjs(a.started_at).format('HH:mm'), fmtDur(a.duration_min), a.peak_value && a.alarm_type.endsWith('TEMP') ? t('，峰值 {0}℃', [a.peak_value]) : ''])).join(t('；'))} />
      )}
      <div className="iot-rooms">
        {(rooms.data ?? []).map((r) => <RoomCard key={r.id} r={r} active={r.id === rid} onClick={() => setRoomId(r.id)} />)}
      </div>
      <Card size="small" title={<Space>{room?.room_name ?? t('冷间')} {t('温湿度曲线')}<span style={{ fontWeight: 400, fontSize: 14, color: '#94a3b8' }}>{t('绿色带 = 设定区间，橙色块 = 开门')}</span></Space>}
        extra={<Segmented size="small" value={hours} onChange={(v) => setHours(v as number)} options={[{ label: t('24 小时'), value: 24 }, { label: t('7 天'), value: 168 }, { label: t('30 天'), value: 720 }]} />}>
        {series.data?.length ? <EChart option={tempChart} height={300} /> : <Empty description={t('暂无读数')} style={{ padding: 40 }} />}
      </Card>
      <Row gutter={12}>
        <Col xs={24} xl={14}>
          <Card size="small" title={<Space><AlertOutlined />{t('告警')}{unacked.length > 0 && <Badge count={unacked.length} />}</Space>}
            extra={<Segmented size="small" value={alarmMode} onChange={(v) => setAlarmMode(v as typeof alarmMode)} options={[{ label: t('待处理'), value: 'active' }, { label: t('近 90 天'), value: 'all' }]} />}>
            <Table<Alarm> size="small" rowKey="id" dataSource={alarmRows} loading={alarmMode === 'all' && history.isLoading} pagination={{ pageSize: 8, showSizeChanger: false }}
              locale={{ emptyText: <Space direction="vertical" style={{ padding: 16 }}><CheckCircleOutlined style={{ fontSize: 28, color: '#16a34a' }} />{t('所有冷间运行正常')}</Space> }}
              columns={[
                { title: t('类型'), dataIndex: 'alarm_type', width: 86, render: (v) => <Tag color={ALARM[v]?.color}>{ALARM[v]?.label ?? v}</Tag> },
                { title: t('冷间 / 设备'), render: (_, a) => <div>{a.room_name}<div className="mono" style={{ fontSize: 14, color: '#94a3b8' }}>{a.device_code}</div></div> },
                { title: t('开始'), dataIndex: 'started_at', render: (v) => dayjs(v).format('MM-DD HH:mm') },
                { title: t('持续'), dataIndex: 'duration_min', render: (v, a) => <Space size={4}>{fmtDur(v)}{!a.ended_at && <Badge status="processing" color="red" text={t('进行中')} />}</Space> },
                { title: t('峰值'), dataIndex: 'peak_value', render: (v, a) => (a.alarm_type.endsWith('TEMP') ? <b className="mono" style={{ color: '#dc2626' }}>{v}℃</b> : <span className="mono">{v} {t('分')}</span>) },
                { title: t('处置'), render: (_, a) => (a.acked_at
                  ? <Tooltip title={a.ack_note}><span style={{ color: '#16a34a' }}><CheckCircleOutlined /> {a.acked_by} {dayjs(a.acked_at).format('MM-DD HH:mm')}</span></Tooltip>
                  : canAck ? <Button size="small" type="primary" danger={!a.ended_at} onClick={() => { form.resetFields(); setAcking(a); }}>{t('确认处置')}</Button>
                    : <span style={{ color: '#d97706' }}><ClockCircleOutlined /> {t('待确认')}</span>) },
              ]} />
          </Card>
        </Col>
        <Col xs={24} xl={10}>
          <Card size="small" title={t('{0} 开门温升冲击（近 7 天）', [room?.room_name ?? ''])}>
            <Row gutter={8} style={{ marginBottom: 8 }}>
              {[[t('开门次数'), impStats.n, t('次')], [t('累计开门'), Math.round(impStats.mins), t('分')], [t('平均温升'), impStats.rise.toFixed(1), '℃'], [t('平均恢复'), impStats.rec.toFixed(0), t('分')]].map(([l, v, u]) => (
                <Col span={6} key={l as string}><div className="mini-kpi"><label>{l}</label><b className="mono">{v}<i>{u}</i></b></div></Col>))}
            </Row>
            {imp.length ? <EChart option={impChart} height={200} /> : <Empty description={t('近 7 天无开门记录')} />}
            <Typography.Text type="secondary" style={{ fontSize: 14 }}>{t('温升 = 开门期间及关门后峰值 − 开门前温度；恢复 = 关门后回到开门前 +0.5℃ 所需时间。最大温升')} {impStats.maxRise.toFixed(1)}{t('℃。')}</Typography.Text>
          </Card>
        </Col>
      </Row>
      <Card size="small" title={<Space><ThunderboltOutlined />{t('制冷能耗（近 30 天）')}</Space>}>
        <Row gutter={12}>
          <Col xs={24} xl={15}>{en.length ? <EChart option={energyChart} height={260} /> : <Empty />}</Col>
          <Col xs={24} xl={9}>
            <Table size="small" rowKey="room" pagination={false} dataSource={energySum} columns={[
              { title: t('冷间'), dataIndex: 'room', render: (v, r) => <Space size={4}>{v}<Tag bordered={false} color={r.metered ? 'blue' : 'default'}>{r.metered ? t('独立表') : t('总表分摊')}</Tag></Space> },
              { title: t('电量 kWh'), dataIndex: 'kwh', align: 'right', render: (v) => <span className="mono">{Math.round(v).toLocaleString()}</span> },
              { title: t('电费'), dataIndex: 'amount', align: 'right', render: (v) => <span className="mono">¥{Math.round(v).toLocaleString()}</span> },
              { title: <Tooltip title={t('电量 ÷ 日均在库吨位 ÷ 天数')}>{t('单吨日电耗')}</Tooltip>, align: 'right', render: (_, r) => <b className="mono">{r.tonDays ? (r.kwh / r.tonDays).toFixed(2) : '-'}</b> },
            ]} />
            <Typography.Text type="secondary" style={{ fontSize: 14, display: 'block', marginTop: 8 }}>
              {t('独立电表冷间取表计电量；共用总表冷间按"容积 × 温区权重"分摊电费后按当日总表单价折回电量。电费已两级分摊到批次，进入批次净利与 3PL 成本。')}
            </Typography.Text>
          </Col>
        </Row>
      </Card>
      <Modal title={acking ? t('确认处置 · {0} {1}', [acking.room_name, ALARM[acking.alarm_type]?.label]) : ''} open={!!acking} onCancel={() => setAcking(null)} confirmLoading={ack.isPending} destroyOnClose
        onOk={async () => { const v = await form.validateFields().catch(() => null); if (!v) return; ack.mutate({ id: acking!.id, note: v.note ?? '' }); }}>
        {acking && <Alert type={acking.ended_at ? 'info' : 'warning'} showIcon style={{ marginBottom: 12 }}
          message={t('{0} 起 {1}{2}{3}', [dayjs(acking.started_at).format('MM-DD HH:mm'), fmtDur(acking.duration_min), acking.ended_at ? t('，已恢复') : t('，仍在进行'), acking.peak_value && acking.alarm_type.endsWith('TEMP') ? t('，峰值 {0}℃（阈值 {1}℃）', [acking.peak_value, acking.threshold_c]) : ''])} />}
        <Form form={form} layout="vertical">
          <Form.Item name="note" label={t('处置说明')} rules={acking?.alarm_type.endsWith('TEMP') ? [{ required: true, min: 4, message: t('温度告警须写明原因与处置（至少 4 个字），留作冷链合规记录') }] : []}>
            <Input.TextArea rows={3} placeholder={t('如：压缩机高压保护跳机，已复位；抽检货物中心温度 -17.2℃ 合格')} />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
