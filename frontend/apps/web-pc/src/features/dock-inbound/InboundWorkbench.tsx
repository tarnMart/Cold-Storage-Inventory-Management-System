import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AgGridReact } from 'ag-grid-react';
import type { CellFocusedEvent, CellValueChangedEvent, ColDef, GridApi, IRowNode } from 'ag-grid-community';
import {
  App, Alert, Button, Card, Checkbox, Col, DatePicker, Descriptions, Divider, Form, Input, InputNumber, Modal, Result, Row, Select, Space, Table, Tag, Tooltip,
} from 'antd';
import { CheckCircleOutlined, DeleteOutlined, PlusOutlined, PrinterOutlined, WarningOutlined } from '@ant-design/icons';
import { D, isNumeric, deviationPct, exceedsTolerance, kgToTon, netWeight, sum, TEMP_ZONES } from '@cold/shared-core';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import dayjs from 'dayjs';
import { api, newIdemKey, can, type List } from '../../api/client';
import { useActiveSkus, useLocations, useOwners } from '../../api/hooks';
import type { OpenPOLine } from '../../api/types';
import type { InboundResp } from '../../api/types';
import { useDock } from '../../stores/dock';
import { ScalePanel } from '../../components/ScalePanel';
import { PageHead } from '../../components/PageHead';
import { SourceCell } from '../../components/cells';
import { printPalletLabels, type PalletLabel } from '../../hardware/printer';
import { gridTheme, ZONE_COLOR } from '../../theme';
import { scaleSim } from '../../hardware/scaleSimulator';
import { t } from '../../i18n';

interface Line {
  id: number; loc_code?: string; lpn_code: string; qty: number | null; gross_kg: string; pallet_tare_kg: string;
  weight_source?: 'SCALE_AUTO' | 'MANUAL_INPUT'; raw_scale_kg?: string; manual_reason?: string;
}
let seq = 1;
const blank = (): Line => ({ id: seq++, lpn_code: '', qty: null, gross_kg: '', pallet_tare_kg: '25' });
const FROZEN_ZONES = ['FROZEN', 'DEEP_FREEZE'];

export function InboundWorkbench({ initMode = false }: { initMode?: boolean }) {
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const ownerId: number | undefined = Form.useWatch('owner_id', form);
  const skuId: number | undefined = Form.useWatch('sku_id', form);
  const centerTemp: number | undefined = Form.useWatch('cargo_center_temp_c', form);
  const { data: owners } = useOwners();
  const { data: skus } = useActiveSkus(ownerId);
  const { data: locations } = useLocations();
  const sku = skus?.find((s) => s.id === skuId);
  // 自营货主按采购单收货：选中采购单行后商品、单价、供应商以订单为准（服务端同样强制）
  const owner = owners?.find((o) => o.id === ownerId);
  const poLineId: number | undefined = Form.useWatch('po_line_id', form);
  const openLines = useQuery({ queryKey: ['po-open-lines', ownerId], enabled: !initMode && !!owner?.is_self_operated,
    queryFn: () => api.get<List<OpenPOLine>>(`/api/v1/purchase/open-lines?owner_id=${ownerId}`), select: (d) => d.items });
  const poLine = openLines.data?.find((l) => l.id === poLineId);
  const pickPOLine = (id?: number) => {
    const l = openLines.data?.find((x) => x.id === id);
    if (l) form.setFieldsValue({ sku_id: l.sku_id, unit_purchase_cost: l.unit_price, supplier_name: l.supplier_name });
    else form.setFieldsValue({ unit_purchase_cost: undefined, supplier_name: undefined });
  };
  const [rows, setRows] = useState<Line[]>(() => [blank(), blank(), blank(), blank()]);
  const [result, setResult] = useState<{ resp: InboundResp; labels: PalletLabel[] } | null>(null);
  const gridRef = useRef<GridApi<Line> | null>(null);
  const idemKey = useRef(newIdemKey());
  const qc = useQueryClient();

  const net = useCallback((r: Line) => (sku && r.gross_kg ? netWeight(r.gross_kg, r.qty || 0, sku.tare_weight_kg, r.pallet_tare_kg || 0) : ''), [sku]);
  const isWarn = useCallback((r: Line) => !!(sku && r.qty && r.gross_kg && exceedsTolerance(net(r), r.qty, sku.std_unit_weight_kg, sku.weight_tolerance_pct)), [sku, net]);
  // 只列出与商品温区兼容的库位，从源头减少误操作（后端仍会强校验）
  const locOptions = useMemo(() => (locations ?? []).filter((l) => !l.is_locked && l.temp_zone !== 'STAGING' &&
    (!sku || (sku.req_temp_zone === 'CHILLED' ? l.temp_zone === 'CHILLED' : l.temp_zone !== 'CHILLED' && (sku.req_temp_zone !== 'DEEP_FREEZE' || l.temp_zone === 'DEEP_FREEZE')))), [locations, sku]);
  const tempAlarm = !initMode && sku && centerTemp !== undefined && centerTemp !== null &&
    (FROZEN_ZONES.includes(sku.req_temp_zone) ? centerTemp > -12 : centerTemp > 8);

  const cols = useMemo<ColDef<Line>[]>(() => [
    { headerName: '#', width: 60, valueGetter: (p) => (p.node?.rowPinned ? t('合计') : (p.node?.rowIndex ?? 0) + 1), cellStyle: { color: '#94a3b8', fontWeight: 400 } },
    { field: 'loc_code', headerName: t('上架库位 *'), editable: (p) => !p.node.rowPinned, cellEditor: 'agSelectCellEditor', cellEditorParams: { values: locOptions.map((l) => l.loc_code) }, width: 160,
      cellStyle: (p) => (!p.node.rowPinned && !p.value && p.data?.qty ? { background: '#fef2f2' } : null) },
    { field: 'lpn_code', headerName: t('托盘码 LPN'), editable: (p) => !p.node.rowPinned, width: 150, cellRenderer: (p: { value: string; node: { rowPinned?: string } }) => p.value || (p.node.rowPinned ? '' : <span style={{ color: '#cbd5e1' }}>{t('自动生成')}</span>) },
    { field: 'qty', headerName: t('件数 *'), editable: (p) => !p.node.rowPinned, cellEditor: 'agNumberCellEditor', cellEditorParams: { min: 1, precision: 0 }, width: 80, type: 'rightAligned', cellClass: 'mono' },
    { field: 'gross_kg', headerName: t('毛重 kg（空格锁磅）*'), editable: (p) => !p.node.rowPinned, width: 170, type: 'rightAligned', cellClass: 'mono',
      suppressKeyboardEvent: (p) => {
        // 该列内空格永远是"锁磅"：即使 Tab 进入后处于编辑态，也取消编辑并抓取稳定读数
        if (p.event.key !== ' ' || p.node.rowPinned) return false;
        if (p.event.type === 'keydown') {
          p.event.preventDefault();
          if (p.editing) p.api.stopEditing(true);
          lockRef.current(p.node);
        }
        return true;
      },
      cellStyle: (p) => (p.node.rowPinned ? { fontWeight: 600, color: '#0f172a' } : p.data?.weight_source === 'MANUAL_INPUT' ? { color: '#dc2626', fontWeight: 600 } : p.data?.weight_source === 'SCALE_AUTO' ? { color: '#15803d', fontWeight: 600 } : null) },
    { field: 'pallet_tare_kg', headerName: t('托盘皮重'), editable: (p) => !p.node.rowPinned, width: 90, type: 'rightAligned', cellClass: 'mono' },
    { headerName: t('净重 kg'), colId: 'net', width: 110, type: 'rightAligned', cellClass: 'mono', valueGetter: (p) => (p.node?.rowPinned ? p.data?.gross_kg : p.data ? net(p.data) : ''), cellStyle: { color: '#0f172a', fontWeight: 600 } },
    { headerName: t('均重偏差'), colId: 'dev', width: 100, type: 'rightAligned',
      valueGetter: (p) => (!p.node?.rowPinned && sku && p.data?.qty && p.data.gross_kg ? deviationPct(net(p.data), p.data.qty, sku.std_unit_weight_kg) : ''),
      cellRenderer: (p: { value: string; data?: Line }) => (p.value ? <Tag color={p.data && isWarn(p.data) ? 'orange' : 'default'} bordered={false} className="mono">{Number(p.value) > 0 ? '+' : ''}{p.value}%</Tag> : null) },
    { field: 'weight_source', headerName: t('重量来源'), width: 90, cellRenderer: SourceCell },
    { field: 'manual_reason', headerName: t('改重原因（手输必填）'), editable: (p) => !p.node.rowPinned, flex: 1, minWidth: 160,
      cellStyle: (p) => (!p.node.rowPinned && p.data?.weight_source === 'MANUAL_INPUT' && !p.value ? { background: '#fef2f2' } : null) },
  ], [sku, locOptions, net, isWarn]);

  const syncRows = () => { const all: Line[] = []; gridRef.current?.forEachNode((n) => n.data && all.push(n.data)); setRows(all); };
  const lockScaleInto = (node: { data?: Line; setData: (d: Line) => void }) => {
    const { scaleConnected, stable, weightKg } = useDock.getState();
    if (!scaleConnected) return void message.warning(t('地磅未连接（可在右侧开启模拟地磅演示）'));
    if (!stable) return void message.warning(t('读数未稳定，请稍候再锁磅'));
    node.setData({ ...node.data!, gross_kg: weightKg, raw_scale_kg: weightKg, weight_source: 'SCALE_AUTO', manual_reason: '' });
    syncRows();
  };
  const lockRef = useRef<(n: IRowNode<Line>) => void>(() => {});
  lockRef.current = (n) => lockScaleInto(n as never);
  // 模拟地磅：聚焦某行毛重时按 件数×标准件重+皮重 生成贴近真实的读数（±3%）
  const onFocus = (e: CellFocusedEvent<Line>) => {
    if (!useDock.getState().simulated || !sku || e.rowPinned || typeof e.column !== 'object' || e.column?.getColId() !== 'gross_kg' || e.rowIndex == null) return;
    const r = gridRef.current?.getDisplayedRowAtIndex(e.rowIndex)?.data;
    if (!r?.qty || r.gross_kg) return;
    const base = D(sku.std_unit_weight_kg).plus(sku.tare_weight_kg).times(r.qty).plus(r.pallet_tare_kg || 0);
    scaleSim.load(base.times(0.97 + Math.random() * 0.05).toNumber());
  };
  const onEdit = (e: CellValueChangedEvent<Line>) => {
    const f = e.colDef.field;
    if ((f === 'gross_kg' || f === 'pallet_tare_kg') && e.data) {
      const v = String(e.newValue ?? '').trim();
      if (v && !isNumeric(v)) {
        message.error(t('重量只能填写非负数字'));
        e.node.setData({ ...e.data, [f]: e.oldValue ?? '' });
        return syncRows();
      }
      if (f === 'gross_kg' && e.oldValue !== e.newValue) e.node.setData({ ...e.data, gross_kg: v, weight_source: v ? 'MANUAL_INPUT' : undefined });
    }
    syncRows();
  };
  const lockFocused = () => {
    const cell = gridRef.current?.getFocusedCell();
    const node = cell ? gridRef.current?.getDisplayedRowAtIndex(cell.rowIndex) : undefined;
    if (!node || node.rowPinned) return void message.info(t('请先点选要锁磅的行'));
    lockScaleInto(node);
  };

  const filled = rows.filter((r) => r.qty && r.gross_kg);
  const totalQty = filled.reduce((a, r) => a + Number(r.qty), 0);
  const totalNet = sku ? sum(filled.map(net)) : '0.000';
  const warnRows = filled.filter(isWarn).length;
  const manualRows = filled.filter((r) => r.weight_source === 'MANUAL_INPUT').length;

  const submit = useMutation({
    mutationFn: async () => {
      const v = await form.validateFields().catch(() => null);
      if (!v) throw new Error(t('请完善标红的必填项'));
      if (!filled.length) throw new Error(t('请至少录入一行件数和毛重'));
      const locMap = new Map(locations?.map((l) => [l.loc_code, l.id]));
      for (const [i, r] of filled.entries()) {
        if (!r.loc_code) throw new Error(t('第 {0} 行未选择上架库位', [i + 1]));
        if (r.weight_source === 'MANUAL_INPUT' && !r.manual_reason) throw new Error(t('第 {0} 行为人工手输重量，必须填写改重原因', [i + 1]));
        if (!D(net(r)).greaterThan(0)) throw new Error(t('第 {0} 行净重 ≤ 0，请检查皮重', [i + 1]));
      }
      const resp = await api.post<InboundResp>(initMode ? '/api/v1/inventory/init-assign' : '/api/v1/inbound/receive-putaway', {
        ...v,
        prod_date: v.prod_date.format('YYYY-MM-DD'),
        inbound_date: v.inbound_date?.format('YYYY-MM-DD'),
        unit_purchase_cost: String(v.unit_purchase_cost ?? 0),
        supervisor_approved: !!v.supervisor_approved,
        po_line_id: v.po_line_id ?? 0,
        approver_username: v.approver_username ?? '', approver_password: v.approver_password ?? '',
        lines: filled.map((r) => ({
          location_id: locMap.get(r.loc_code!), lpn_code: r.lpn_code, qty: Number(r.qty), gross_kg: r.gross_kg, pallet_tare_kg: r.pallet_tare_kg || '0',
          weight_source: r.weight_source ?? 'MANUAL_INPUT', raw_scale_kg: r.raw_scale_kg ?? null, manual_reason: r.manual_reason ?? '',
        })),
      }, idemKey.current);
      const labels = resp.lines.map((l, i) => ({ lpn: l.lpn_code, batchNo: resp.batch_no, skuName: sku?.sku_name ?? '', expDate: resp.exp_date, qty: Number(filled[i]?.qty ?? 0), netKg: l.net_kg }));
      return { resp, labels };
    },
    onSuccess: async (r) => {
      setResult(r);
      idemKey.current = newIdemKey();
      qc.invalidateQueries({ queryKey: ['balances'] }); qc.invalidateQueries({ queryKey: ['overview'] });
      const via = await printPalletLabels(r.labels);
      if (via === 'browser') message.info(t('本地打印桥未连接，已降级为浏览器打印'));
    },
    onError: (e: Error) => { message.error(e.message); },
  });

  // 本人有超温收货授权权限可直接勾选；否则须主管现场输入账号密码（服务端校验并留痕）
  const selfApprove = can('inbound.temp_override');
  const approving = Form.useWatch('supervisor_approved', form);
  const reset = () => { setResult(null); setRows([blank(), blank(), blank(), blank()]); form.resetFields(['order_no', 'carriage_temp_c', 'cargo_center_temp_c', 'supervisor_approved', 'approver_username', 'approver_password', 'po_line_id']); qc.invalidateQueries({ queryKey: ['po-open-lines'] }); };

  useEffect(() => {
    const h = (e: KeyboardEvent) => { if (e.ctrlKey && e.key === 'Enter' && !submit.isPending) { e.preventDefault(); submit.mutate(); } };
    window.addEventListener('keydown', h);
    return () => window.removeEventListener('keydown', h);
  }, [submit]);

  return (
    <div className="page">
      <PageHead title={initMode ? t('期初盘点赋码') : t('月台入库 · 测温验收与抄码组盘')}
        sub={initMode ? t('老库上线不停业：按巷道逐托过磅/标重录入，生成 INIT_INVENTORY 期初批次并贴码') : t('到车测温 → 逐托过磅（空格锁磅）→ 指派库位 → 过账并静默打印托盘标')}
        extra={<Space size={12} style={{ fontSize: 13, color: '#64748b' }}><span><span className="kbd">Space</span> {t('锁磅')}</span><span><span className="kbd">Enter</span> {t('编辑/下一行')}</span><span><span className="kbd">Ctrl</span>+<span className="kbd">Enter</span> {t('过账')}</span></Space>} />
      <Row gutter={12} align="top">
        <Col xs={24} xl={17}>
          <Space direction="vertical" size={12} style={{ width: '100%' }}>
            <Card size="small" title={initMode ? t('建账信息') : t('到车与质检')}>
              <Form form={form} layout="vertical" initialValues={{ owner_id: 1, prod_date: dayjs().subtract(7, 'day') }} requiredMark="optional">
                <Row gutter={12}>
                  <Col span={5}><Form.Item name="owner_id" label={t('货主')} rules={[{ required: true }]}>
                    <Select options={owners?.map((o) => ({ value: o.id, label: <Space size={4}>{o.owner_name}{o.is_self_operated ? <Tag color="blue" bordered={false}>{t('自营')}</Tag> : <Tag bordered={false}>{t('代管')}</Tag>}</Space> }))} onChange={() => form.setFieldsValue({ sku_id: undefined, po_line_id: undefined, unit_purchase_cost: undefined, supplier_name: undefined })} />
                  </Form.Item></Col>
                  <Col span={7}><Form.Item name="sku_id" label={t('商品')} rules={[{ required: true, message: t('请选择商品') }]}>
                    <Select showSearch optionFilterProp="label" placeholder={t('编码 / 名称搜索')} disabled={!!poLine} options={skus?.map((s) => ({ value: s.id, label: `${s.sku_code} ${s.sku_name}` }))} />
                  </Form.Item></Col>
                  <Col span={4}><Form.Item name="order_no" label={t('入库单号')} rules={[{ required: true, message: t('必填') }]}><Input placeholder={t('如 IN20261215-01')} /></Form.Item></Col>
                  <Col span={4}><Form.Item name="prod_date" label={t('生产日期')} rules={[{ required: true }]}><DatePicker style={{ width: '100%' }} /></Form.Item></Col>
                  <Col span={4}><Form.Item name="unit_purchase_cost" label={t('采购单价 元/kg')} tooltip={poLine ? t('以采购单为准') : undefined}><InputNumber min={0} stringMode disabled={!!poLine} style={{ width: '100%' }} placeholder={t('自营必填')} /></Form.Item></Col>
                </Row>
                {!initMode && owner?.is_self_operated && (
                  <Row gutter={12}>
                    <Col span={12}><Form.Item name="po_line_id" label={t('关联采购单')} tooltip={t('自营进货按采购单收货：单价、供应商以订单为准，件数不能超过未到数量')}
                      extra={poLine ? <span>{poLine.supplier_name} {t('· 订')} {poLine.order_qty} {t('件，已到')} {poLine.received_qty}{t('，')}<b style={{ color: '#d97706' }}>{t('本单最多可收')} {poLine.remaining_qty} {t('件')}</b>{poLine.expected_date ? t(' · 预计 {0}', [poLine.expected_date]) : ''}</span>
                        : openLines.data?.length === 0 ? t('该货主暂无待收货的采购单（不选即为临时采购，需手填单价）') : t('不选即为临时采购，需手填单价与供应商')}>
                      <Select allowClear showSearch optionFilterProp="label" placeholder={t('选择待收货的采购单行')} onChange={pickPOLine} loading={openLines.isLoading}
                        options={openLines.data?.map((l) => ({ value: l.id, label: t('{0} #{1} · {2} · 剩 {3} 件 · ¥{4}/kg', [l.po_no, l.line_no, l.sku_name, l.remaining_qty, Number(l.unit_price)]) }))} /></Form.Item></Col>
                    {poLine && totalQty > poLine.remaining_qty && <Col span={12}><Alert type="error" showIcon style={{ marginTop: 30 }} message={t('本次 {0} 件，超出采购单剩余 {1} 件', [totalQty, poLine.remaining_qty])} /></Col>}
                  </Row>)}
                <Row gutter={12}>
                  {initMode ? (
                    <Col span={5}><Form.Item name="inbound_date" label={t('预估原入库日')} tooltip={t('影响 FEFO 顺序与库龄')}><DatePicker style={{ width: '100%' }} /></Form.Item></Col>
                  ) : (<>
                    <Col span={5}><Form.Item name="carriage_temp_c" label={t('车厢实测温度')} rules={[{ required: true, message: t('必测') }]}><InputNumber addonAfter="℃" style={{ width: '100%' }} /></Form.Item></Col>
                    <Col span={5}><Form.Item name="cargo_center_temp_c" label={t('商品中心温度')} rules={[{ required: true, message: t('必测') }]}
                      validateStatus={tempAlarm ? 'warning' : undefined} help={tempAlarm ? t('超出收货标准，需主管授权') : undefined}><InputNumber addonAfter="℃" style={{ width: '100%' }} /></Form.Item></Col>
                    <Col span={5}><Form.Item name="quarantine_cert_no" label={t('动检证/报关单号')}><Input /></Form.Item></Col>
                    <Col span={4}><Form.Item name="supplier_name" label={t('供应商')}><Input disabled={!!poLine} /></Form.Item></Col>
                    {tempAlarm && <Col span={5}><Form.Item name="supervisor_approved" label={t('质检异常')} valuePropName="checked">
                      <Checkbox>{selfApprove ? t('本人授权收货') : t('主管现场授权')}</Checkbox></Form.Item></Col>}
                    {tempAlarm && approving && !selfApprove && <>
                      <Col span={5}><Form.Item name="approver_username" label={t('授权主管账号')} rules={[{ required: true, message: t('请主管输入账号') }]}><Input autoComplete="off" /></Form.Item></Col>
                      <Col span={5}><Form.Item name="approver_password" label={t('授权主管密码')} rules={[{ required: true, message: t('请主管输入密码') }]}><Input.Password autoComplete="new-password" /></Form.Item></Col>
                    </>}
                  </>)}
                </Row>
              </Form>
              {sku && (
                <Descriptions size="small" column={5} style={{ background: '#f8fafc', padding: '6px 10px', borderRadius: 6 }}>
                  <Descriptions.Item label={t('要求温区')}><Tag color={ZONE_COLOR[sku.req_temp_zone]}>{t(TEMP_ZONES[sku.req_temp_zone as keyof typeof TEMP_ZONES])}</Tag></Descriptions.Item>
                  <Descriptions.Item label={t('标准件重')}>{sku.std_unit_weight_kg} kg</Descriptions.Item>
                  <Descriptions.Item label={t('单件皮重')}>{sku.tare_weight_kg} kg</Descriptions.Item>
                  <Descriptions.Item label={t('浮动阈值')}>±{sku.weight_tolerance_pct}%</Descriptions.Item>
                  <Descriptions.Item label={t('可选库位')}>{locOptions.length} {t('个')}</Descriptions.Item>
                </Descriptions>
              )}
            </Card>

            <Card size="small" title={t('抄码明细')} styles={{ body: { padding: 8 } }} extra={
              <Space>
                <Button size="small" icon={<PlusOutlined />} onClick={() => setRows([...rows, blank()])}>{t('加一行')}</Button>
                <Button size="small" icon={<DeleteOutlined />} onClick={() => {
                  const sel = new Set(gridRef.current?.getSelectedRows().map((r) => r.id));
                  if (!sel.size) return void message.info(t('请先勾选要删除的行'));
                  setRows(rows.filter((r) => !sel.has(r.id)));
                }}>{t('删除选中')}</Button>
              </Space>}>
              {!sku && <Alert type="info" showIcon message={t('请先选择商品，系统将按商品温区过滤可上架库位并计算净重与偏差')} style={{ marginBottom: 8 }} />}
              <div style={{ height: 380 }}>
                <AgGridReact<Line>
                  theme={gridTheme} rowData={rows} columnDefs={cols} getRowId={(p) => String(p.data.id)} rowSelection={{ mode: 'multiRow', enableClickSelection: false, isRowSelectable: (n) => !n.rowPinned }}
                  onGridReady={(p) => (gridRef.current = p.api)} onCellFocused={onFocus} onCellValueChanged={onEdit}
                  enterNavigatesVertically enterNavigatesVerticallyAfterEdit stopEditingWhenCellsLoseFocus
                  rowClassRules={{ 'row-warn': (p) => !!p.data && !p.node.rowPinned && isWarn(p.data) }}
                  pinnedBottomRowData={[{ id: -1, lpn_code: t('{0} 托', [filled.length]), qty: totalQty, gross_kg: totalNet, pallet_tare_kg: '' }]}
                />
              </div>
            </Card>
          </Space>
        </Col>

        <Col xs={24} xl={7}>
          <div className="sticky-side">
            <ScalePanel hint={<Button size="small" type="link" onClick={lockFocused} style={{ padding: 0 }}>{t('锁磅到选中行')}</Button>} />
            <Card size="small" title={t('本单汇总')}>
              <Row gutter={[8, 12]}>
                <Col span={12}><div style={{ color: '#64748b', fontSize: 13 }}>{t('托数 / 件数')}</div><div className="mono" style={{ fontSize: 20, fontWeight: 600 }}>{filled.length} / {totalQty}</div></Col>
                <Col span={12}><div style={{ color: '#64748b', fontSize: 13 }}>{t('净重合计')}</div><div className="mono" style={{ fontSize: 20, fontWeight: 600 }}>{kgToTon(totalNet)}<span style={{ fontSize: 13 }}> {t('吨')}</span></div></Col>
              </Row>
              <Divider style={{ margin: '12px 0' }} />
              <Space direction="vertical" size={6} style={{ width: '100%' }}>
                <Space style={{ justifyContent: 'space-between', width: '100%' }}><span>{t('均重超差')}</span>{warnRows ? <Tag color="orange" icon={<WarningOutlined />}>{warnRows} {t('行')}</Tag> : <Tag color="green">{t('无')}</Tag>}</Space>
                <Space style={{ justifyContent: 'space-between', width: '100%' }}><span>{t('人工手输重量')}</span>{manualRows ? <Tag color="red">{manualRows} {t('行（将进入风控审计）')}</Tag> : <Tag color="green">{t('全部地磅直读')}</Tag>}</Space>
                {!initMode && <Space style={{ justifyContent: 'space-between', width: '100%' }}><span>{t('温控质检')}</span>{tempAlarm ? <Tag color="red">{t('中心温度超标')}</Tag> : centerTemp !== undefined && centerTemp !== null ? <Tag color="green">{t('合格')}</Tag> : <Tag>{t('未录入')}</Tag>}</Space>}
              </Space>
              <Button type="primary" size="large" block icon={<PrinterOutlined />} style={{ marginTop: 14 }} loading={submit.isPending} disabled={!filled.length} onClick={() => submit.mutate()}>
                {t('过账并打印托盘标')}
              </Button>
            </Card>
          </div>
        </Col>
      </Row>

      <Modal open={!!result} footer={null} width={720} onCancel={reset} destroyOnClose>
        {result && (
          <Result status="success" icon={<CheckCircleOutlined />} title={t('过账成功 · 批次 {0}', [result.resp.batch_no])}
            subTitle={t('共 {0} 托，净重 {1} kg，到期日 {2}', [result.labels.length, sum(result.labels.map((l) => l.netKg)), result.resp.exp_date])}
            extra={[
              <Button key="p" icon={<PrinterOutlined />} onClick={() => printPalletLabels(result.labels)}>{t('补打托盘标')}</Button>,
              <Button key="n" type="primary" onClick={reset}>{t('继续下一车')}</Button>,
            ]}>
            <Table size="small" rowKey="lpn" pagination={false} dataSource={result.labels.map((l, i) => ({ ...l, dev: result.resp.lines[i]?.deviation_pct, warn: result.resp.lines[i]?.out_of_tolerance }))} columns={[
              { title: t('托盘码'), dataIndex: 'lpn', render: (v) => <span className="mono">{v}</span> }, { title: t('件数'), dataIndex: 'qty' },
              { title: t('净重 kg'), dataIndex: 'netKg', render: (v) => <span className="mono">{v}</span> },
              { title: t('均重偏差'), dataIndex: 'dev', render: (v, r) => <Tooltip title={r.warn ? t('超出浮动阈值') : ''}><Tag color={r.warn ? 'orange' : 'default'}>{v}%</Tag></Tooltip> },
            ]} />
          </Result>
        )}
      </Modal>
    </div>
  );
}
