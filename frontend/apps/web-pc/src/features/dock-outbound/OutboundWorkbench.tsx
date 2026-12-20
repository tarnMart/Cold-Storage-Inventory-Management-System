import { useEffect, useRef, useState } from 'react';
import {
  App, Alert, Button, Card, Col, Descriptions, Divider, Empty, Form, Input, InputNumber, Progress, Result, Row, Select, Space, Steps, Table, Tag, Typography,
} from 'antd';
import { BarcodeOutlined, CheckCircleFilled, PrinterOutlined, RedoOutlined, ScanOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { D, amount, deviationPct, exceedsTolerance, kgToTon, sum } from '@cold/shared-core';
import { api, newIdemKey, type List } from '../../api/client';
import { useActiveSkus, useOwners } from '../../api/hooks';
import type { AllocateResp, OpenSOLine, PickLine, WeighShipResp } from '../../api/types';
import { useDock } from '../../stores/dock';
import { ScalePanel } from '../../components/ScalePanel';
import { PageHead } from '../../components/PageHead';
import { useBarcodeGun } from '../../hardware/useBarcodeGun';
import { scaleSim } from '../../hardware/scaleSimulator';
import { esc, printHtml } from '../../lib/printHtml';
import { t } from '../../i18n';

interface Check { scanned: boolean; qty: number; net_kg: string; weight_source?: 'SCALE_AUTO' | 'MANUAL_INPUT'; raw_scale_kg?: string; manual_reason?: string }

export function OutboundWorkbench() {
  const { message, modal } = App.useApp();
  const [form] = Form.useForm();
  const ownerId: number | undefined = Form.useWatch('owner_id', form);
  const skuId: number | undefined = Form.useWatch('sku_id', form);
  const { data: owners } = useOwners();
  const { data: skus } = useActiveSkus(ownerId);
  const sku = skus?.find((s) => s.id === skuId);
  // 自营货主按销售单配货：客户、售价、商品以订单为准，件数不超过未发数量（服务端同样强制）
  const owner = owners?.find((o) => o.id === ownerId);
  const soLineId: number | undefined = Form.useWatch('so_line_id', form);
  const openSO = useQuery({ queryKey: ['so-open-lines', ownerId], enabled: !!owner?.is_self_operated,
    queryFn: () => api.get<List<OpenSOLine>>(`/api/v1/sales/open-lines?owner_id=${ownerId}`), select: (d) => d.items });
  const soLine = openSO.data?.find((l) => l.id === soLineId);
  const pickSOLine = (id?: number) => {
    const l = openSO.data?.find((x) => x.id === id);
    if (l) form.setFieldsValue({ sku_id: l.sku_id, unit_sale_price: l.unit_price, customer_name: l.customer_name, qty: Math.min(l.open_qty, l.available_qty) || undefined });
    else form.setFieldsValue({ unit_sale_price: undefined, customer_name: undefined });
  };
  const [order, setOrder] = useState<AllocateResp | null>(null);
  const [meta, setMeta] = useState<{ customer?: string; plate?: string; price?: string; so?: string }>({});
  const [checks, setChecks] = useState<Record<number, Check>>({});
  const [current, setCurrent] = useState<number | null>(null);
  const [scanText, setScanText] = useState('');
  const [done, setDone] = useState<WeighShipResp | null>(null);
  const allocKey = useRef(newIdemKey());
  const shipKey = useRef(newIdemKey());
  const qc = useQueryClient();

  const allocate = useMutation({
    mutationFn: async () => {
      const v = await form.validateFields().catch(() => null);
      if (!v) throw new Error(t('请完善标红的必填项'));
      setMeta({ customer: v.customer_name, plate: v.vehicle_plate, price: v.unit_sale_price ? String(v.unit_sale_price) : undefined, so: soLine?.so_no });
      if (soLine && v.qty > soLine.open_qty) throw new Error(t('超出销售单未发数量：最多 {0} 件', [soLine.open_qty]));
      return api.post<AllocateResp>('/api/v1/outbound/allocate-fefo', {
        owner_id: v.owner_id, customer_name: v.customer_name, vehicle_plate: v.vehicle_plate, so_no: soLine?.so_no ?? '',
        items: [{ sku_id: v.sku_id, qty: v.qty, unit_sale_price: v.unit_sale_price ? String(v.unit_sale_price) : null }],
      }, allocKey.current);
    },
    onSuccess: (r) => {
      setOrder(r); setDone(null); setCurrent(null); allocKey.current = newIdemKey(); qc.invalidateQueries({ queryKey: ['so-open-lines'] });
      setChecks(Object.fromEntries(r.picks.map((p) => [p.allocation_id, { scanned: false, qty: p.qty, net_kg: '' }])));
      message.success(t('已按 FEFO 锁定 {0} 个托盘', [r.picks.length]));
    },
    onError: (e: Error) => { message.error(e.message); },
  });

  const handleScan = (code: string) => {
    if (!order || done) return;
    const p = order.picks.find((x) => x.lpn_code === code.trim());
    if (!p) return void message.error(t('托盘 {0} 不在本单拣货指令中，请核对', [code]));
    setChecks((c) => ({ ...c, [p.allocation_id]: { ...c[p.allocation_id], scanned: true } }));
    setCurrent(p.allocation_id);
    if (useDock.getState().simulated) scaleSim.load(Number(p.est_weight_kg) * (0.995 + Math.random() * 0.006));
    message.success(t('已复核 {0}，请推上地磅', [p.lpn_code]));
  };
  useBarcodeGun(handleScan);

  const upd = (id: number, patch: Partial<Check>) => setChecks((c) => ({ ...c, [id]: { ...c[id], ...patch } }));
  const lockScale = () => {
    if (current === null) return void message.warning(t('请先扫描托盘码'));
    const { scaleConnected, stable, weightKg } = useDock.getState();
    if (!scaleConnected) return void message.warning(t('地磅未连接（可开启模拟地磅演示）'));
    if (!stable) return void message.warning(t('读数未稳定'));
    upd(current, { net_kg: weightKg, raw_scale_kg: weightKg, weight_source: 'SCALE_AUTO', manual_reason: '' });
    const next = order?.picks.find((p) => p.allocation_id !== current && !checks[p.allocation_id]?.scanned);
    if (next) message.info(t('下一托：{0}（{1}）', [next.lpn_code, next.loc_code]));
  };
  useEffect(() => {
    const h = (e: KeyboardEvent) => { if (e.key === 'F2') { e.preventDefault(); lockScale(); } };
    window.addEventListener('keydown', h);
    return () => window.removeEventListener('keydown', h);
  });

  const ship = useMutation({
    mutationFn: () => {
      for (const p of order!.picks) {
        const c = checks[p.allocation_id];
        if (!c.scanned) throw new Error(t('托盘 {0} 未扫码复核', [p.lpn_code]));
        if (!D(c.net_kg).greaterThan(0)) throw new Error(t('托盘 {0} 未过磅', [p.lpn_code]));
        if (c.weight_source === 'MANUAL_INPUT' && !c.manual_reason) throw new Error(t('托盘 {0} 为手输重量，须填写原因', [p.lpn_code]));
      }
      return api.post<WeighShipResp>('/api/v1/outbound/weigh-ship', {
        order_no: order!.order_no,
        lines: order!.picks.map((p) => {
          const c = checks[p.allocation_id];
          return { allocation_id: p.allocation_id, scanned_lpn: p.lpn_code, qty: c.qty, net_kg: c.net_kg,
            weight_source: c.weight_source ?? 'MANUAL_INPUT', raw_scale_kg: c.raw_scale_kg ?? null, manual_reason: c.manual_reason ?? '' };
        }),
      }, shipKey.current);
    },
    onSuccess: (r) => { setDone(r); shipKey.current = newIdemKey(); qc.invalidateQueries({ queryKey: ['balances'] }); qc.invalidateQueries({ queryKey: ['overview'] }); },
    onError: (e: Error) => { message.error(e.message); },
  });

  const picks = order?.picks ?? [];
  const scannedN = picks.filter((p) => checks[p.allocation_id]?.scanned).length;
  const weighedN = picks.filter((p) => D(checks[p.allocation_id]?.net_kg || 0).greaterThan(0)).length;
  const totalNet = sum(picks.map((p) => checks[p.allocation_id]?.net_kg || 0));
  const totalQty = picks.reduce((a, p) => a + (checks[p.allocation_id]?.qty ?? 0), 0);
  const step = done ? 2 : order ? 1 : 0;
  // 波次拣货单：按拣货优先级（库位顺序）排列，叉车工持单到库位取托拉至月台
  const printPickList = () => {
    if (!order) return;
    const rows = [...picks].sort((a, b) => a.loc_code.localeCompare(b.loc_code)).map((p, i) =>
      `<tr><td>${i + 1}</td><td><b>${esc(p.loc_code)}</b></td><td>${esc(p.lpn_code)}</td><td>${esc(p.batch_no)}</td><td>${esc(p.exp_date)}</td><td class="num">${esc(p.qty)}</td><td class="num">${esc(D(p.est_weight_kg).toFixed(1))}</td><td>□</td></tr>`).join('');
    printHtml(t('拣货单 {0}', [order.order_no]), `
      <h1>${t('FEFO 波次拣货单')}</h1>
      <div class="meta"><span>${t('单号：')}${esc(order.order_no)}</span><span>${t('商品：')}${esc(sku?.sku_name ?? '')}</span><span>${t('客户：')}${esc(meta.customer ?? '-')}</span>${meta.so ? `<span>${t('销售单：')}${esc(meta.so)}</span>` : ''}<span>${t('车牌：')}${esc(meta.plate ?? '-')}</span><span>${t('打印：')}${esc(dayjs().format('MM-DD HH:mm'))}</span></div>
      <table><thead><tr><th>#</th><th>${t('库位')}</th><th>${t('托盘 LPN')}</th><th>${t('批次')}</th><th>${t('到期')}</th><th>${t('件数')}</th><th>${t('估重 kg')}</th><th>${t('已取')}</th></tr></thead><tbody>${rows}</tbody></table>
      <div class="total">${t('共')} ${picks.length} ${t('托 /')} ${esc(picks.reduce((a, p) => a + p.qty, 0))} ${t('件')}</div>
      <div class="sign"><span>${t('拣货人：__________')}</span><span>${t('复核人：__________')}</span></div>`);
  };
  const cancel = useMutation({
    mutationFn: () => api.post<{ released_qty: number }>('/api/v1/outbound/cancel', { order_no: order!.order_no }, newIdemKey()),
    onSuccess: (r) => { message.success(t('已取消，释放锁定 {0} 件', [r.released_qty])); qc.invalidateQueries({ queryKey: ['balances'] }); restart(); },
    onError: (e: Error) => { message.error(e.message); },
  });
  const confirmCancel = () => modal.confirm({
    title: t('取消本出库单？'), content: t('将释放全部 FEFO 锁定库存，已扫码/过磅记录会丢弃。'), okText: t('取消出库单'), okButtonProps: { danger: true }, cancelText: t('返回'),
    onOk: () => cancel.mutateAsync(),
  });
  const restart = () => { setOrder(null); setDone(null); setChecks({}); setCurrent(null); form.resetFields(['qty', 'customer_name', 'vehicle_plate', 'unit_sale_price', 'so_line_id']); qc.invalidateQueries({ queryKey: ['so-open-lines'] }); };

  return (
    <div className="page">
      <PageHead title={t('月台出库 · FEFO 配货与过磅复核')} sub={t('开单按件 FEFO 锁库 → 扫托盘码复核 → 过磅取实重 → 硬扣库存（尾箱干耗自动平账）')}
        extra={<Space size={12} style={{ fontSize: 13, color: '#64748b' }}><span><BarcodeOutlined /> {t('扫码枪随时可扫')}</span><span><span className="kbd">F2</span> {t('锁磅')}</span></Space>} />
      <Card size="small" className="no-print"><Steps size="small" current={step} items={[{ title: t('开单配货'), description: t('FEFO 软锁') }, { title: t('扫码过磅'), description: t('{0}/{1} 已复核', [scannedN, picks.length]) }, { title: t('出库完成'), description: t('打印送货单') }]} /></Card>

      {!order && (
        <Card size="small" title={t('出库开单')}>
          <Form form={form} layout="vertical" initialValues={{ owner_id: 1 }} requiredMark="optional">
            {owner?.is_self_operated && (
              <Row gutter={12}>
                <Col span={14}><Form.Item name="so_line_id" label={t('按销售单发货')} tooltip={t('自营出货按销售单配货：客户、售价以订单为准，件数不能超过未发数量')}
                  extra={soLine ? <span>{soLine.customer_name} {t('· 订')} {soLine.order_qty} {t('件，已发')} {soLine.shipped_qty}{soLine.allocated_qty ? t('、配货中 {0}', [soLine.allocated_qty]) : ''}{t('，')}
                    <b style={{ color: '#d97706' }}>{t('本车最多')} {soLine.open_qty} {t('件')}</b>{t('（可用库存')} {soLine.available_qty}{t('）')}{soLine.delivery_address ? t(' · 送 {0}', [soLine.delivery_address]) : ''}</span>
                    : openSO.data?.length === 0 ? t('暂无待发货的销售单（不选即为现场零售，需手填客户与单价）') : t('不选即为现场零售，需手填客户与单价')}>
                  <Select allowClear showSearch optionFilterProp="label" placeholder={t('选择待发货的销售单行')} onChange={pickSOLine} loading={openSO.isLoading}
                    options={openSO.data?.map((l) => ({ value: l.id, label: t('{0} · {1} · {2} · 待发 {3} 件{4}', [l.so_no, l.customer_name, l.sku_name, l.open_qty, l.available_qty < l.open_qty ? t('（库存仅 {0}）', [l.available_qty]) : '']) }))} /></Form.Item></Col>
              </Row>)}
            <Row gutter={12}>
              <Col span={4}><Form.Item name="owner_id" label={t('货主')} rules={[{ required: true }]}><Select options={owners?.map((o) => ({ value: o.id, label: o.owner_name }))} onChange={() => form.setFieldsValue({ sku_id: undefined, so_line_id: undefined, unit_sale_price: undefined, customer_name: undefined })} /></Form.Item></Col>
              <Col span={6}><Form.Item name="sku_id" label={t('商品')} rules={[{ required: true, message: t('请选择商品') }]}><Select showSearch optionFilterProp="label" disabled={!!soLine} options={skus?.map((s) => ({ value: s.id, label: `${s.sku_code} ${s.sku_name}` }))} /></Form.Item></Col>
              <Col span={3}><Form.Item name="qty" label={t('出库件数')} rules={[{ required: true, message: t('必填') }]}><InputNumber min={1} max={soLine?.open_qty} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
              <Col span={3}><Form.Item name="unit_sale_price" label={t('销售单价 元/kg')}><InputNumber min={0} stringMode disabled={!!soLine} style={{ width: '100%' }} /></Form.Item></Col>
              <Col span={4}><Form.Item name="customer_name" label={t('客户')}><Input disabled={!!soLine} /></Form.Item></Col>
              <Col span={4}><Form.Item name="vehicle_plate" label={t('提货车牌')}><Input placeholder={t('粤B·12345')} /></Form.Item></Col>
            </Row>
            <Button type="primary" icon={<ThunderboltOutlined />} loading={allocate.isPending} onClick={() => allocate.mutate()}>{t('FEFO 自动配货并锁库')}</Button>
            <Typography.Text type="secondary" style={{ marginLeft: 12, fontSize: 13 }}>{t('按 到期日 → 入库日 → 拆零位 → 离月台距离 自动选批次')}</Typography.Text>
          </Form>
        </Card>
      )}

      {order && !done && (
        <Row gutter={12} align="top">
          <Col xs={24} xl={17}>
            <Card size="small" title={<Space>{t('拣货复核清单')}<Tag className="mono">{order.order_no}</Tag>{meta.so && <Tag color="blue" className="mono">{t('销售单')} {meta.so}</Tag>}{meta.customer && <span style={{ fontWeight: 400, color: '#64748b' }}>{meta.customer}</span>}</Space>}
              extra={<Space><Button size="small" icon={<PrinterOutlined />} onClick={printPickList}>{t('打印拣货单')}</Button><Input size="small" prefix={<ScanOutlined />} placeholder={t('无扫码枪时手输托盘码回车')} value={scanText} style={{ width: 240 }}
                onChange={(e) => setScanText(e.target.value)} onPressEnter={() => { handleScan(scanText); setScanText(''); }} /></Space>}>
              <Table<PickLine> rowKey="allocation_id" size="small" pagination={false} dataSource={picks}
                onRow={(p) => ({ onClick: () => checks[p.allocation_id]?.scanned && setCurrent(p.allocation_id), style: { cursor: 'pointer', background: p.allocation_id === current ? '#e8f1ff' : undefined } })}
                columns={[
                  { title: t('状态'), width: 80, render: (_, p) => { const c = checks[p.allocation_id];
                    return D(c?.net_kg || 0).greaterThan(0) ? <Tag color="green" icon={<CheckCircleFilled />}>{t('已过磅')}</Tag> : c?.scanned ? <Tag color="blue">{t('待过磅')}</Tag> : <Tag>{t('待扫码')}</Tag>; } },
                  { title: t('库位'), dataIndex: 'loc_code', render: (v) => <span className="mono">{v}</span> },
                  { title: t('托盘 LPN'), dataIndex: 'lpn_code', render: (v) => <b className="mono">{v}</b> },
                  { title: t('批次 / 到期'), render: (_, p) => <div><div className="mono" style={{ fontSize: 13 }}>{p.batch_no}</div><div style={{ fontSize: 13, color: dayjs(p.exp_date).diff(dayjs(), 'day') < 30 ? '#dc2626' : '#64748b' }}>{t('到期')} {p.exp_date}</div></div> },
                  { title: t('预占件'), dataIndex: 'qty', align: 'right' },
                  { title: t('账面估重'), dataIndex: 'est_weight_kg', align: 'right', render: (v) => <span className="mono">{D(v).toFixed(1)}</span> },
                  { title: t('实发件'), width: 90, render: (_, p) => <InputNumber size="small" min={1} max={p.qty} precision={0} value={checks[p.allocation_id]?.qty} onChange={(v) => upd(p.allocation_id, { qty: Number(v) })} style={{ width: 70 }} /> },
                  { title: t('实测净重 kg'), width: 150, render: (_, p) => {
                    const c = checks[p.allocation_id];
                    const warn = sku && c?.net_kg && exceedsTolerance(c.net_kg, c.qty, sku.std_unit_weight_kg, sku.weight_tolerance_pct);
                    return <Space direction="vertical" size={0}>
                      <InputNumber size="small" stringMode value={c?.net_kg || undefined} status={warn ? 'warning' : undefined} style={{ width: 120, color: c?.weight_source === 'MANUAL_INPUT' ? '#dc2626' : '#15803d', fontWeight: 600 }}
                        onChange={(v) => upd(p.allocation_id, { net_kg: String(v ?? ''), weight_source: 'MANUAL_INPUT' })} />
                      {warn && sku && <span style={{ fontSize: 12, color: '#d97706' }}>{t('均重偏差')} {deviationPct(c.net_kg, c.qty, sku.std_unit_weight_kg)}%</span>}
                    </Space>;
                  } },
                  { title: t('改重原因'), render: (_, p) => { const c = checks[p.allocation_id];
                    return c?.weight_source === 'MANUAL_INPUT' ? <Input size="small" status={c.manual_reason ? undefined : 'error'} placeholder={t('必填')} value={c.manual_reason} onChange={(e) => upd(p.allocation_id, { manual_reason: e.target.value })} />
                      : c?.weight_source === 'SCALE_AUTO' ? <Tag color="green" bordered={false}>{t('地磅直读')}</Tag> : null; } },
                ]} />
              {picks.length === 0 && <Empty />}
            </Card>
          </Col>
          <Col xs={24} xl={7}>
            <div className="sticky-side">
              <ScalePanel hint={<Button size="small" type="link" style={{ padding: 0 }} onClick={lockScale}>{t('锁磅到当前托 (F2)')}</Button>} />
              <Card size="small" title={t('复核进度')}>
                <Space direction="vertical" style={{ width: '100%' }} size={4}>
                  <span style={{ fontSize: 13 }}>{t('扫码复核')} {scannedN}/{picks.length}</span><Progress percent={picks.length ? Math.round((scannedN / picks.length) * 100) : 0} size="small" />
                  <span style={{ fontSize: 13 }}>{t('过磅')} {weighedN}/{picks.length}</span><Progress percent={picks.length ? Math.round((weighedN / picks.length) * 100) : 0} size="small" strokeColor="#16a34a" />
                </Space>
                <Divider style={{ margin: '12px 0' }} />
                <Row gutter={8}>
                  <Col span={12}><div style={{ color: '#64748b', fontSize: 13 }}>{t('实发件数')}</div><div className="mono" style={{ fontSize: 20, fontWeight: 600 }}>{totalQty}</div></Col>
                  <Col span={12}><div style={{ color: '#64748b', fontSize: 13 }}>{t('实重合计')}</div><div className="mono" style={{ fontSize: 20, fontWeight: 600 }}>{kgToTon(totalNet)}<span style={{ fontSize: 13 }}> {t('吨')}</span></div></Col>
                </Row>
                {meta.price && <Alert style={{ marginTop: 10 }} type="info" message={<span>{t('预计应收')} <b className="mono">¥ {amount(totalNet, meta.price)}</b>{t('（')}{meta.price} {t('元/kg × 实重）')}</span>} />}
                <Space direction="vertical" style={{ width: '100%', marginTop: 12 }}>
                  <Button type="primary" size="large" block icon={<PrinterOutlined />} disabled={weighedN < picks.length} loading={ship.isPending} onClick={() => ship.mutate()}>{t('确认出库')}</Button>
                  <Button block danger icon={<RedoOutlined />} loading={cancel.isPending} onClick={confirmCancel}>{t('取消本单并释放锁库')}</Button>
                </Space>
              </Card>
            </div>
          </Col>
        </Row>
      )}

      {done && (
        <Card size="small">
          <Result status="success" title={t('出库过账完成')} subTitle={t('单号 {0}', [done.order_no])} className="no-print"
            extra={[<Button key="p" icon={<PrinterOutlined />} onClick={() => window.print()}>{t('打印送货单')}</Button>, <Button key="n" type="primary" onClick={restart}>{t('下一单')}</Button>]} />
          <div style={{ maxWidth: 820, margin: '0 auto', border: '1px solid #e5e9f0', padding: 20, borderRadius: 6 }}>
            <Typography.Title level={4} style={{ textAlign: 'center', marginTop: 0 }}>{t('冷库出库过磅送货单')}</Typography.Title>
            <Descriptions size="small" column={3} bordered>
              <Descriptions.Item label={t('单号')}><span className="mono">{done.order_no}</span></Descriptions.Item>
              <Descriptions.Item label={t('客户')}>{meta.customer || '-'}</Descriptions.Item>
              {meta.so && <Descriptions.Item label={t('销售单')}><span className="mono">{meta.so}</span></Descriptions.Item>}
              <Descriptions.Item label={t('车牌')}>{meta.plate || '-'}</Descriptions.Item>
              <Descriptions.Item label={t('商品')}>{sku?.sku_name}</Descriptions.Item>
              <Descriptions.Item label={t('件数')}>{done.total_qty}</Descriptions.Item>
              <Descriptions.Item label={t('实重')}>{done.total_net_kg} kg</Descriptions.Item>
              <Descriptions.Item label={t('单价')}>{meta.price ? t('{0} 元/kg', [meta.price]) : '-'}</Descriptions.Item>
              <Descriptions.Item label={t('应收金额')}><b>¥ {done.receivable_amount}</b></Descriptions.Item>
              <Descriptions.Item label={t('尾箱干耗核销')}>{done.auto_shrinkage_kg} kg</Descriptions.Item>
            </Descriptions>
            <Table size="small" style={{ marginTop: 12 }} rowKey="allocation_id" pagination={false} dataSource={picks} columns={[
              { title: t('托盘'), dataIndex: 'lpn_code' }, { title: t('批次'), dataIndex: 'batch_no' }, { title: t('到期'), dataIndex: 'exp_date' },
              { title: t('件数'), render: (_, p) => checks[p.allocation_id]?.qty }, { title: t('实重 kg'), render: (_, p) => checks[p.allocation_id]?.net_kg },
              { title: t('来源'), render: (_, p) => (checks[p.allocation_id]?.weight_source === 'SCALE_AUTO' ? t('地磅') : t('手输')) },
            ]} />
            <Row style={{ marginTop: 28, color: '#475569' }}><Col span={8}>{t('司磅员：________')}</Col><Col span={8}>{t('复核员：________')}</Col><Col span={8}>{t('提货人签字：________')}</Col></Row>
          </div>
        </Card>
      )}
    </div>
  );
}
