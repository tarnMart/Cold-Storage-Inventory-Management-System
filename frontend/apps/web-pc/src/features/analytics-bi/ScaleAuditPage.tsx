import { Alert, Card, Progress, Table, Tag } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { api, type List } from '../../api/client';
import { PageHead } from '../../components/PageHead';

type Row = { operator_id: number; display_name: string; total: number; manual: number; manual_pct: string; red_flag: boolean };

export function ScaleAuditPage() {
  const { data, isLoading, error } = useQuery({ queryKey: ['scale-audit'], queryFn: () => api.get<List<Row>>('/api/v1/bi/scale-audit'), select: (d) => d.items });
  return (
    <div className="page">
      <PageHead title="改磅风控审计" sub="近 30 天各操作员人工手输覆盖地磅读数的占比，超过 5% 亮红灯；原始磅值在流水中永久留痕" />
      {error && <Alert type="warning" showIcon message={(error as Error).message} description="该报表仅老板 / 财务角色可见" />}
      <Card size="small">
        <Table<Row> rowKey="operator_id" loading={isLoading} dataSource={data} pagination={false} locale={{ emptyText: '近 30 天暂无过磅单据' }} columns={[
          { title: '操作员', dataIndex: 'display_name', render: (v, r) => v ?? `#${r.operator_id}` },
          { title: '过磅单据', dataIndex: 'total', align: 'right' }, { title: '人工手输', dataIndex: 'manual', align: 'right' },
          { title: '手输占比', dataIndex: 'manual_pct', width: 280, render: (v, r) => <Progress percent={Number(v)} size="small" status={r.red_flag ? 'exception' : 'normal'} format={(p) => `${p}%`} /> },
          { title: '风险', render: (_, r) => (r.red_flag ? <Tag color="red">红灯 · 需核查</Tag> : <Tag color="green">正常</Tag>) },
        ]} />
      </Card>
    </div>
  );
}
