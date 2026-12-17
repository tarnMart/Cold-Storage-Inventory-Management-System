import { useEffect, useState } from 'react';
import { App as AntApp, Avatar, Badge, ConfigProvider, Dropdown, Layout, Menu, Space, Tooltip, type MenuProps } from 'antd';
import {
  AuditOutlined, DashboardOutlined, DatabaseOutlined, ExportOutlined, ImportOutlined, LogoutOutlined,
  AccountBookOutlined, BellOutlined, FundOutlined, HeatMapOutlined, ThunderboltOutlined, ScanOutlined, SettingOutlined, TeamOutlined, UserOutlined,
} from '@ant-design/icons';
import zhCN from 'antd/locale/zh_CN';
import 'dayjs/locale/zh-cn';
import dayjs from 'dayjs';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { HashRouter, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { AllCommunityModule, ModuleRegistry } from 'ag-grid-community';
import { auth } from '../api/client';
import { antdTheme } from '../theme';
import '../theme/global.css';
import { Login } from './Login';
import { ScaleStatusPill } from '../components/ScalePanel';
import { Dashboard } from '../features/dashboard/Dashboard';
import { InboundWorkbench } from '../features/dock-inbound/InboundWorkbench';
import { OutboundWorkbench } from '../features/dock-outbound/OutboundWorkbench';
import { BalancePage } from '../features/inventory/BalancePage';
import { HeatmapPage } from '../features/inventory/HeatmapPage';
import { ScaleAuditPage } from '../features/analytics-bi/ScaleAuditPage';
import { ProfitPage } from '../features/analytics-bi/ProfitPage';
import { IoTPage } from '../features/iot/IoTPage';
import { useActiveAlarms } from '../features/iot/api';
import { MasterDataPage } from '../features/master-data/MasterDataPage';
import { BillingPage } from '../features/billing/BillingPage';
import { ROLES, UsersPage } from '../features/system/UsersPage';

ModuleRegistry.registerModules([AllCommunityModule]);
dayjs.locale('zh-cn');
const qc = new QueryClient({ defaultOptions: { queries: { staleTime: 10_000, retry: 1, refetchOnWindowFocus: false } } });


// 菜单按角色可见（后端接口另有强制鉴权，这里只是减少无权入口）
const ALL = ['BOSS', 'FINANCE', 'DOCK_CLERK', 'KEEPER'];
const ACCESS: Record<string, string[]> = {
  '/dashboard': ALL, '/inbound': ['BOSS', 'DOCK_CLERK'], '/outbound': ['BOSS', 'DOCK_CLERK'], '/init': ['BOSS', 'DOCK_CLERK'],
  '/inventory': ALL, '/heatmap': ALL, '/iot': ALL, '/audit': ['BOSS', 'FINANCE'], '/profit': ['BOSS', 'FINANCE'], '/billing': ['BOSS', 'FINANCE'], '/master': ALL, '/users': ['BOSS'],
};
type MenuItem = { key?: string; icon?: React.ReactNode; label: string; type?: 'group'; children?: MenuItem[] };
const filterMenu = (items: MenuItem[], role: string): MenuItem[] => items
  .map((i) => (i.children ? { ...i, children: filterMenu(i.children, role) } : i))
  .filter((i) => (i.children ? i.children.length > 0 : ACCESS[i.key!]?.includes(role)));

const MENU: MenuItem[] = [
  { key: '/dashboard', icon: <DashboardOutlined />, label: '经营驾驶舱' },
  { type: 'group' as const, label: '月台作业', children: [
    { key: '/inbound', icon: <ImportOutlined />, label: '入库抄码' },
    { key: '/outbound', icon: <ExportOutlined />, label: '出库过磅' },
    { key: '/init', icon: <ScanOutlined />, label: '期初赋码' },
  ] },
  { type: 'group' as const, label: '库存与风控', children: [
    { key: '/inventory', icon: <DatabaseOutlined />, label: '批次库存台账' },
    { key: '/heatmap', icon: <HeatMapOutlined />, label: '库位热力图' },
    { key: '/iot', icon: <ThunderboltOutlined />, label: '温控与能耗' },
    { key: '/audit', icon: <AuditOutlined />, label: '改磅风控审计' },
  ] },
  { type: 'group' as const, label: '经营与财务', children: [
    { key: '/profit', icon: <FundOutlined />, label: '批次真实净利' },
    { key: '/billing', icon: <AccountBookOutlined />, label: '3PL 月结对账' },
  ] },
  { type: 'group' as const, label: '系统', children: [
    { key: '/master', icon: <SettingOutlined />, label: '基础资料' },
    { key: '/users', icon: <TeamOutlined />, label: '用户与角色' },
  ] },
];

function Clock() {
  const [now, setNow] = useState(dayjs());
  useEffect(() => { const t = setInterval(() => setNow(dayjs()), 1000); return () => clearInterval(t); }, []);
  return <span className="mono clock">{now.format('MM-DD ddd HH:mm:ss')}</span>;
}

/** 顶栏告警铃：进行中告警红色脉冲，待确认数为角标 */
function AlarmBell() {
  const nav = useNavigate();
  const { data } = useActiveAlarms();
  const open = (data ?? []).filter((a) => !a.ended_at).length;
  const pending = (data ?? []).filter((a) => !a.acked_at).length;
  return (
    <Tooltip title={open ? `${open} 条告警进行中` : pending ? `${pending} 条告警待确认` : '温控运行正常'}>
      <Badge count={pending} size="small" offset={[-2, 2]}>
        <span className={`alarm-bell${open ? ' ringing' : ''}`} onClick={() => nav('/iot')}><BellOutlined /></span>
      </Badge>
    </Tooltip>
  );
}

function Shell() {
  const nav = useNavigate();
  const loc = useLocation();
  const [collapsed, setCollapsed] = useState(false);
  const user = auth.user();
  const dark = loc.pathname === '/dashboard';
  if (!auth.token) return <Navigate to="/login" replace />;
  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Layout.Sider width={200} collapsible collapsed={collapsed} onCollapse={setCollapsed} style={{ position: 'sticky', top: 0, height: '100vh' }}>
        <div className="brand">
          <span className="brand-logo">❄</span>{!collapsed && <div><div className="brand-name">冷链智控</div><div className="brand-sub">COLD-CHAIN WMS</div></div>}
        </div>
        <Menu theme="dark" mode="inline" selectedKeys={[loc.pathname]} items={filterMenu(MENU, user?.role ?? '') as MenuProps['items']} onClick={(e) => nav(e.key)} />
      </Layout.Sider>
      <Layout>
        <Layout.Header className={`app-header${dark ? ' dark' : ''}`}>
          <Space size={14}><span className="park">演示冷库园区</span><Clock /></Space>
          <Space size={16}>
            <AlarmBell />
            <ScaleStatusPill />
            <Dropdown menu={{ items: [{ key: 'logout', icon: <LogoutOutlined />, label: '退出登录', onClick: () => { auth.clear(); nav('/login'); } }] }}>
              <Space style={{ cursor: 'pointer' }}>
                <Avatar size="small" icon={<UserOutlined />} style={{ background: '#1062d6' }} />
                <span>{user?.name}</span><span style={{ color: '#94a3b8', fontSize: 12 }}>{ROLES[user?.role ?? '']?.label ?? user?.role}</span>
              </Space>
            </Dropdown>
          </Space>
        </Layout.Header>
        <Layout.Content style={{ padding: 16 }} className={dark ? 'content-dark' : 'content-light'} key={loc.pathname}>
          <Routes>
            <Route path="/dashboard" element={<Dashboard />} />
            <Route path="/inbound" element={<InboundWorkbench />} />
            <Route path="/outbound" element={<OutboundWorkbench />} />
            <Route path="/init" element={<InboundWorkbench key="init" initMode />} />
            <Route path="/inventory" element={<BalancePage />} />
            <Route path="/heatmap" element={<HeatmapPage />} />
            <Route path="/iot" element={<IoTPage />} />
            <Route path="/audit" element={<ScaleAuditPage />} />
            <Route path="/profit" element={<ProfitPage />} />
            <Route path="/master" element={<MasterDataPage />} />
            <Route path="/billing" element={<BillingPage />} />
            <Route path="/users" element={<UsersPage />} />
            <Route path="*" element={<Navigate to="/dashboard" replace />} />
          </Routes>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}

export function App() {
  return (
    <ConfigProvider locale={zhCN} theme={antdTheme}>
      <AntApp>
        <QueryClientProvider client={qc}>
          <HashRouter>
            <Routes>
              <Route path="/login" element={<Login />} />
              <Route path="/*" element={<Shell />} />
            </Routes>
          </HashRouter>
        </QueryClientProvider>
      </AntApp>
    </ConfigProvider>
  );
}
