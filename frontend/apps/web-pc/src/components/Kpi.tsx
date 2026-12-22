import { Card, Space } from 'antd';

export function Kpi({ icon, color, label, value, unit, foot }: { icon: React.ReactNode; color: string; label: string; value: React.ReactNode; unit?: string; foot?: React.ReactNode }) {
  return (
    <Card className="kpi-card" size="small">
      <Space align="start" size={12}>
        <div className="kpi-icon" style={{ background: `${color}1a`, color }}>{icon}</div>
        <div>
          <div style={{ color: '#64748b', fontSize: 14 }}>{label}</div>
          <div className="mono" style={{ fontSize: 26, fontWeight: 600, color: '#0f172a' }}>{value}<span style={{ fontSize: 14, color: '#64748b', marginLeft: 4 }}>{unit}</span></div>
          {foot && <div style={{ fontSize: 14, color: '#94a3b8' }}>{foot}</div>}
        </div>
      </Space>
    </Card>
  );
}
