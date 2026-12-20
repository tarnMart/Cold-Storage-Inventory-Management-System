import { Tag } from 'antd';
import type { CustomCellRendererProps } from 'ag-grid-react';
import { t } from '../i18n';

export function SourceCell(p: CustomCellRendererProps) {
  if (p.node.rowPinned || !p.value) return null;
  return p.value === 'SCALE_AUTO' ? <Tag color="green" bordered={false}>{t('地磅')}</Tag> : p.value === 'MANUAL_INPUT' ? <Tag color="red" bordered={false}>{t('手输')}</Tag> : <Tag bordered={false}>{t('系统')}</Tag>;
}
