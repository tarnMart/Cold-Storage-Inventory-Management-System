import { useMemo, useState } from 'react';
import { AgGridReact } from 'ag-grid-react';
import type { ColDef } from 'ag-grid-community';
import { Alert, Button, Card, Col, Descriptions, Form, Input, InputNumber, Modal, Row, Segmented, Select, Space, Tag } from 'antd';
import { DownloadOutlined, ReloadOutlined, SearchOutlined, SwapOutlined, AuditOutlined as CountOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { kgToTon, sum } from '@cold/shared-core';
import { api, type List } from '../../api/client';
import { useLocations, useOwners, useSave } from '../../api/hooks';
import { can  } from '../../api/client';
import { PageHead } from '../../components/PageHead';
import { Kpi } from '../../components/Kpi';
import { gridTheme } from '../../theme';
import { AlertOutlined, DatabaseOutlined, LockOutlined } from '@ant-design/icons';
import { t } from '../../i18n';

type Row = { id: number; owner_name: string; sku_code: string; sku_name: string; batch_no: string; exp_date: string; loc_code: string; lpn_code: string;
  inv_status: string; qty: number; locked_qty: number; weight_kg: string; locked_weight_kg: string; days_to_expire: number; near_expiry: boolean };

export function BalancePage() {
  const [ownerId, setOwnerId] = useState(0);
  const [kw, setKw] = useState('');
  const [mode, setMode] = useState<'all' | 'near' | 'locked'>('all');
  const { data: owners } = useOwners();
  const { data, refetch, isFetching } = useQuery({ queryKey: ['balances', ownerId], queryFn: () => api.get<List<Row>>(`/api/v1/inventory/balances?owner_id=${ownerId}`), select: (d) => d.items });
  const [grid, setGrid] = useState<{ exportDataAsCsv: (p?: object) => void } | null>(null);
  const canMove = can('inventory.move'), canCount = can('inventory.adjust'), canOperate = canMove || canCount;
  const { data: locations } = useLocations();
  const [action, setAction] = useState<{ kind: 'move' | 'count'; row: Row } | null>(null);
  const [form] = Form.useForm();
  const move = useSave<object>('/api/v1/inventory/move', ['balances', 'overview'], t('移库完成'), true);
  const adjust = useSave<object>('/api/v1/inventory/cycle-adjust', ['balances', 'overview'], t('盘点差异已过账'), true);
  const openAction = (kind: 'move' | 'count', row: Row) => {
    form.resetFields();
    if (kind === 'count') form.setFieldsValue({ counted_qty: row.qty, counted_weight_kg: row.weight_kg });
    setAction({ kind, row });
  };
  const submitAction = async () => {
    const v = await form.validateFields().catch(() => null);
    if (!v) return;
    try {
      if (action!.kind === 'move') await move.mutateAsync({ balance_id: action!.row.id, to_location_id: v.to_location_id, remark: v.remark ?? '' });
      else await adjust.mutateAsync({ balance_id: action!.row.id, counted_qty: v.counted_qty, counted_weight_kg: String(v.counted_weight_kg ?? '0'), reason: v.reason });
      setAction(null);
    } catch { /* 错误已由 useSave 提示 */ }
  };

  const rows = useMemo(() => (data ?? []).filter((r) =>
    (!kw || `${r.sku_code}${r.sku_name}${r.batch_no}${r.lpn_code}${r.loc_code}`.toLowerCase().includes(kw.toLowerCase())) &&
    (mode === 'all' || (mode === 'near' ? r.near_expiry : r.locked_qty > 0))), [data, kw, mode]);

  const cols = useMemo<ColDef<Row>[]>(() => [
    { field: 'owner_name', headerName: t('货主'), width: 130 },
    { field: 'sku_name', headerName: t('商品'), minWidth: 180, cellRenderer: (p: { data?: Row; value: string }) => p.data ? <span>{p.value} <span style={{ color: '#94a3b8', fontSize: 13 }}>{p.data.sku_code}</span></span> : p.value },
    { field: 'batch_no', headerName: t('批次'), width: 200, cellClass: 'mono' },
    { field: 'loc_code', headerName: t('库位'), width: 140, cellClass: 'mono' },
    { field: 'lpn_code', headerName: 'LPN', width: 140, cellClass: 'mono' },
    { field: 'inv_status', headerName: t('状态'), width: 80, cellRenderer: (p: { value?: string; node: { rowPinned?: string } }) => (p.node.rowPinned || !p.value ? null
      : p.value === 'AVAILABLE' ? <span style={{ color: '#94a3b8' }}>{t('可售')}</span> : <Tag color={p.value === 'HOLD' ? 'orange' : 'red'} bordered={false}>{({ HOLD: t('待检'), DAMAGED: t('报损') } as Record<string, string>)[p.value] ?? p.value}</Tag>) },
    { field: 'qty', headerName: t('件数'), width: 80, type: 'rightAligned', cellClass: 'mono' },
    { field: 'locked_qty', headerName: t('锁定'), width: 70, type: 'rightAligned', cellRenderer: (p: { value: number; node: { rowPinned?: string } }) => (p.node.rowPinned ? p.value : p.value ? <Tag color="blue" bordered={false}>{p.value}</Tag> : <span style={{ color: '#cbd5e1' }}>0</span>) },
    { field: 'weight_kg', headerName: t('实重 kg'), width: 110, type: 'rightAligned', cellClass: 'mono' },
    { field: 'exp_date', headerName: t('到期日'), width: 110, sort: 'asc', cellClass: 'mono' },
    { field: 'days_to_expire', headerName: t('剩余效期'), width: 100, type: 'rightAligned',
      cellRenderer: (p: { value: number; data?: Row; node: { rowPinned?: string } }) => (p.node.rowPinned || p.value === undefined ? null : <Tag color={p.value < 0 ? 'red' : p.data?.near_expiry ? 'orange' : 'green'} bordered={false}>{p.value < 0 ? t('已过期') : t('{0} 天', [p.value])}</Tag>) },
    ...(canOperate ? [{ headerName: t('库内作业'), colId: 'ops', width: 130, pinned: 'right' as const, sortable: false,
      cellRenderer: (p: { data?: Row; node: { rowPinned?: string } }) => (p.node.rowPinned || !p.data ? null : (
        <Space size={0}>
          {canMove && <Button size="small" type="link" icon={<SwapOutlined />} disabled={p.data.locked_qty > 0} onClick={() => openAction('move', p.data!)}>{t('移库')}</Button>}
          {canCount && <Button size="small" type="link" icon={<CountOutlined />} disabled={p.data.locked_qty > 0} onClick={() => openAction('count', p.data!)}>{t('盘点')}</Button>}
        </Space>)) }] : []),
  ], [canOperate]); // eslint-disable-line react-hooks/exhaustive-deps

  const all = data ?? [];
  const totalW = sum(all.map((r) => r.weight_kg));
  const pinned = [{ owner_name: t('合计 {0} 行', [rows.length]), qty: rows.reduce((a, r) => a + r.qty, 0), locked_qty: rows.reduce((a, r) => a + r.locked_qty, 0), weight_kg: sum(rows.map((r) => r.weight_kg)) }] as Row[];
  return (
    <div className="page">
      <PageHead title={t('批次库存台账')} sub={t('最小颗粒度：货主 + 商品 + 批次 + 库位 + 托盘，按 FEFO 排序')} />
      <Row gutter={12}>
        <Col span={8}><Kpi icon={<DatabaseOutlined />} color="#1062d6" label={t('在库')} value={kgToTon(totalW)} unit={t('吨')} foot={t('{0} 件 · {1} 托', [all.reduce((a, r) => a + r.qty, 0), all.length])} /></Col>
        <Col span={8}><Kpi icon={<LockOutlined />} color="#7c3aed" label={t('已锁定待出')} value={all.reduce((a, r) => a + r.locked_qty, 0)} unit={t('件')} foot={t('{0} 吨', [kgToTon(sum(all.map((r) => r.locked_weight_kg)))])} /></Col>
        <Col span={8}><Kpi icon={<AlertOutlined />} color="#dc2626" label={t('临期 / 过期托盘')} value={all.filter((r) => r.near_expiry).length} unit={t('托')} foot={t('建议优先促销清理')} /></Col>
      </Row>
      <Card size="small" styles={{ body: { padding: 10 } }}>
        <Space style={{ marginBottom: 10, width: '100%', justifyContent: 'space-between' }} wrap>
          <Space wrap>
            <Select style={{ width: 180 }} value={ownerId} onChange={setOwnerId} options={[{ value: 0, label: t('全部货主') }, ...(owners ?? []).map((o) => ({ value: o.id, label: o.owner_name }))]} />
            <Input allowClear prefix={<SearchOutlined />} placeholder={t('商品 / 批次 / 库位 / LPN')} style={{ width: 260 }} value={kw} onChange={(e) => setKw(e.target.value)} />
            <Segmented value={mode} onChange={(v) => setMode(v as typeof mode)} options={[{ label: t('全部'), value: 'all' }, { label: t('临期'), value: 'near' }, { label: t('有锁定'), value: 'locked' }]} />
          </Space>
          <Space>
            <Button icon={<ReloadOutlined />} loading={isFetching} onClick={() => refetch()}>{t('刷新')}</Button>
            <Button icon={<DownloadOutlined />} onClick={() => grid?.exportDataAsCsv({ fileName: t('库存台账.csv') })}>{t('导出 CSV')}</Button>
          </Space>
        </Space>
        <div style={{ height: 'calc(100vh - 330px)', minHeight: 360 }}>
          <AgGridReact<Row> theme={gridTheme} rowData={rows} columnDefs={cols} pinnedBottomRowData={pinned} onGridReady={(p) => setGrid(p.api)}
            overlayNoRowsTemplate={t('暂无库存')} defaultColDef={{ sortable: true, resizable: true, tooltipValueGetter: (p) => p.valueFormatted ?? p.value }}
            tooltipShowDelay={400}
            onFirstDataRendered={(p) => p.api.autoSizeAllColumns()} onRowDataUpdated={(p) => p.api.autoSizeAllColumns()} />
        </div>
      </Card>

      <Modal title={action?.kind === 'move' ? t('整托移库') : t('盘点差异调整')} open={!!action} onCancel={() => setAction(null)} onOk={submitAction}
        confirmLoading={move.isPending || adjust.isPending} okText={action?.kind === 'move' ? t('确认移库') : t('过账差异')} destroyOnClose>
        {action && <>
          <Descriptions size="small" column={2} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item label={t('商品')} span={2}>{action.row.sku_name}</Descriptions.Item>
            <Descriptions.Item label="LPN"><span className="mono">{action.row.lpn_code}</span></Descriptions.Item>
            <Descriptions.Item label={t('当前库位')}><span className="mono">{action.row.loc_code}</span></Descriptions.Item>
            <Descriptions.Item label={t('账面件数')}>{action.row.qty}</Descriptions.Item>
            <Descriptions.Item label={t('账面实重')}>{action.row.weight_kg} kg</Descriptions.Item>
          </Descriptions>
          <Form form={form} layout="vertical">
            {action.kind === 'move' ? <>
              <Form.Item name="to_location_id" label={t('目标库位')} rules={[{ required: true, message: t('请选择目标库位') }]} extra={t('系统会校验温区，冻品不能移入保鲜库')}>
                <Select showSearch optionFilterProp="label" options={(locations ?? []).filter((l) => !l.is_locked && l.loc_code !== action.row.loc_code)
                  .map((l) => ({ value: l.id, label: `${l.loc_code}${t('（')}${l.room_name}${t('）')}` }))} />
              </Form.Item>
              <Form.Item name="remark" label={t('备注')}><Input placeholder={t('如：合托 / 腾挪库位')} /></Form.Item>
            </> : <>
              <Row gutter={12}>
                <Col span={12}><Form.Item name="counted_qty" label={t('实盘件数')} rules={[{ required: true }]}><InputNumber min={0} precision={0} style={{ width: '100%' }} /></Form.Item></Col>
                <Col span={12}><Form.Item name="counted_weight_kg" label={t('实盘重量 kg')} rules={[{ required: true }]} extra={t('件数为 0 时重量自动清零')}><InputNumber min={0} stringMode style={{ width: '100%' }} /></Form.Item></Col>
              </Row>
              <Form.Item name="reason" label={t('差异原因')} rules={[{ required: true, message: t('必须填写原因（进入审计流水）') }]}><Input.TextArea rows={2} placeholder={t('如：月度抽盘 / 破损 / 串货')} /></Form.Item>
              <Alert type="warning" showIcon message={t('调整将写入 CYCLE_ADJUST 流水并标记为人工输入，计入改磅风控统计。')} />
            </>}
          </Form>
        </>}
      </Modal>
    </div>
  );
}
