import { Tag } from 'antd';
import type { CustomCellRendererProps } from 'ag-grid-react';

export function SourceCell(p: CustomCellRendererProps) {
  if (p.node.rowPinned || !p.value) return null;
  return p.value === 'SCALE_AUTO' ? <Tag color="green" bordered={false}>地磅</Tag> : p.value === 'MANUAL_INPUT' ? <Tag color="red" bordered={false}>手输</Tag> : <Tag bordered={false}>系统</Tag>;
}
