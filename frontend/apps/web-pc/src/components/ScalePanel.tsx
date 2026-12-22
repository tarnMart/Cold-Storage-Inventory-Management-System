import { Button, Card, Space, Switch, Tooltip, message } from 'antd';
import { ApiOutlined, DisconnectOutlined, ExperimentOutlined, ReloadOutlined } from '@ant-design/icons';
import { scale, WebSerialScaleAdapter } from '../hardware/serialScale';
import { scaleSim } from '../hardware/scaleSimulator';
import { useDock } from '../stores/dock';
import { t } from '../i18n';

/** 工作台右侧大号地磅读数面板 */
export function ScalePanel({ hint }: { hint?: React.ReactNode }) {
  const { scaleConnected, weightKg, stable, simulated, setSimulated } = useDock();
  const cls = !scaleConnected ? 'off' : stable ? 'stable' : 'unstable';
  const toggleSim = async (on: boolean) => {
    if (on) {
      if (scale.isOpen()) await scale.disconnect();
      scaleSim.start();
    } else scaleSim.stop();
    setSimulated(on);
  };
  return (
    <Card size="small" title={<Space><ApiOutlined />{t('电子地磅')}</Space>}
      extra={<Tooltip title={t('无硬件时用于演示/培训')}><Space size={4}><ExperimentOutlined /><span style={{ fontSize: 14 }}>{t('模拟')}</span><Switch size="small" checked={simulated} onChange={toggleSim} /></Space></Tooltip>}>
      <div className={`scale-led ${cls}`}>
        <div style={{ display: 'flex', justifyContent: 'space-between', fontSize: 14, color: '#94a3b8' }}>
          <span>{scaleConnected ? (simulated ? 'SIMULATOR' : 'RS232 · 9600') : 'OFFLINE'}</span>
          <span>{scaleConnected ? (stable ? '● STABLE' : '◐ MOTION') : '○'}</span>
        </div>
        <div className="value mono">{scaleConnected ? weightKg : '----.-'}<span className="unit">kg</span></div>
      </div>
      <Space style={{ marginTop: 10, width: '100%', justifyContent: 'space-between' }}>
        {simulated ? (
          <Button size="small" icon={<ReloadOutlined />} onClick={() => scaleSim.load()}>{t('换一托（模拟上磅）')}</Button>
        ) : scaleConnected ? (
          <Button size="small" icon={<DisconnectOutlined />} onClick={() => scale.disconnect()}>{t('断开')}</Button>
        ) : (
          <Button size="small" type="primary" ghost icon={<ApiOutlined />} disabled={!WebSerialScaleAdapter.supported()}
            onClick={() => scale.connect().catch((e) => message.error(String(e.message ?? e)))}>{t('连接串口地磅')}</Button>
        )}
        <span style={{ fontSize: 14, color: '#64748b' }}>{hint}</span>
      </Space>
    </Card>
  );
}

/** 顶栏小号状态 */
export function ScaleStatusPill() {
  const { scaleConnected, weightKg, stable } = useDock();
  const color = !scaleConnected ? '#94a3b8' : stable ? '#16a34a' : '#f59e0b';
  return (
    <span className="scale-pill">
      <span style={{ width: 8, height: 8, borderRadius: 4, background: color }} />
      {scaleConnected ? <span className="mono">{weightKg} kg</span> : t('地磅离线')}
    </span>
  );
}
