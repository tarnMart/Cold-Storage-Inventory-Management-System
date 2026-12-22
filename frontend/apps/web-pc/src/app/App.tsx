import { useEffect, useState } from 'react';
import { App as AntApp, Avatar, Badge, Button, ConfigProvider, Dropdown, Layout, Menu, Result, Space, Tooltip, type MenuProps } from 'antd';
import {
  AuditOutlined, DashboardOutlined, DatabaseOutlined, ExportOutlined, ImportOutlined, LogoutOutlined,
  AccountBookOutlined, BellOutlined, KeyOutlined, ShoppingCartOutlined, FileTextOutlined, TransactionOutlined, RollbackOutlined, TableOutlined, FundOutlined, HeatMapOutlined, ThunderboltOutlined, ScanOutlined, SettingOutlined, TeamOutlined, UserOutlined,
} from '@ant-design/icons';
import zhCN from 'antd/locale/zh_CN';
import enUS from 'antd/locale/en_US';
import 'dayjs/locale/zh-cn';
import dayjs from 'dayjs';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { HashRouter, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom';
import { AllCommunityModule, ModuleRegistry } from 'ag-grid-community';
import { api, auth } from '../api/client';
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
import { PurchasePage } from '../features/purchase/PurchasePage';
import { SalesPage } from '../features/sales/SalesPage';
import { PartnerLedgerPage } from '../features/ledger/PartnerLedgerPage';
import { ReturnsPage } from '../features/returns/ReturnsPage';
import { StockMovementPage } from '../features/reports/StockMovementPage';
import { useActiveAlarms } from '../features/iot/api';
import { MasterDataPage } from '../features/master-data/MasterDataPage';
import { BillingPage } from '../features/billing/BillingPage';
import { UsersPage } from '../features/system/UsersPage';
import { ChangePassword } from '../features/system/ChangePassword';
import { canRoute, homePath } from './access';
import { lang, t } from '../i18n';
import { LangSwitch } from '../i18n/LangSwitch';

ModuleRegistry.registerModules([AllCommunityModule]);
dayjs.locale(lang === 'en' ? 'en' : 'zh-cn');
document.documentElement.lang = lang === 'en' ? 'en' : 'zh-CN';
document.title = t('冷链智控 WMS');
const qc = new QueryClient({ defaultOptions: { queries: { staleTime: 10_000, retry: 1, refetchOnWindowFocus: false } } });


// 菜单按权限点裁剪（后端接口另有强制鉴权，这里只是减少无权入口）
type MenuItem = { key?: string; icon?: React.ReactNode; label: string; type?: 'group'; children?: MenuItem[] };
const filterMenu = (items: MenuItem[]): MenuItem[] => items
  .map((i) => (i.children ? { ...i, children: filterMenu(i.children) } : i))
  .filter((i) => (i.children ? i.children.length > 0 : canRoute(i.key!)));

const MENU: MenuItem[] = [
  { key: '/dashboard', icon: <DashboardOutlined />, label: t('经营驾驶舱') },
  { type: 'group' as const, label: t('进销存'), children: [
    { key: '/purchase', icon: <ShoppingCartOutlined />, label: t('采购订单') },
    { key: '/sales', icon: <FileTextOutlined />, label: t('销售订单') },
    { key: '/returns', icon: <RollbackOutlined />, label: t('退货管理') },
    { key: '/ledger', icon: <TransactionOutlined />, label: t('往来账款') },
    { key: '/stock-movement', icon: <TableOutlined />, label: t('收发存汇总') },
  ] },
  { type: 'group' as const, label: t('月台作业'), children: [
    { key: '/inbound', icon: <ImportOutlined />, label: t('入库抄码') },
    { key: '/outbound', icon: <ExportOutlined />, label: t('出库过磅') },
    { key: '/init', icon: <ScanOutlined />, label: t('期初赋码') },
  ] },
  { type: 'group' as const, label: t('库存与风控'), children: [
    { key: '/inventory', icon: <DatabaseOutlined />, label: t('批次库存台账') },
    { key: '/heatmap', icon: <HeatMapOutlined />, label: t('库位热力图') },
    { key: '/iot', icon: <ThunderboltOutlined />, label: t('温控与能耗') },
    { key: '/audit', icon: <AuditOutlined />, label: t('改磅风控审计') },
  ] },
  { type: 'group' as const, label: t('经营与财务'), children: [
    { key: '/profit', icon: <FundOutlined />, label: t('批次真实净利') },
    { key: '/billing', icon: <AccountBookOutlined />, label: t('3PL 月结对账') },
  ] },
  { type: 'group' as const, label: t('系统'), children: [
    { key: '/master', icon: <SettingOutlined />, label: t('基础资料') },
    { key: '/users', icon: <TeamOutlined />, label: t('用户与权限') },
  ] },
];

function Clock() {
  const [now, setNow] = useState(dayjs());
  useEffect(() => { const tx = setInterval(() => setNow(dayjs()), 1000); return () => clearInterval(tx); }, []);
  return <span className="mono clock">{now.format('MM-DD ddd HH:mm:ss')}</span>;
}

/** 顶栏告警铃：进行中告警红色脉冲，待确认数为角标 */
function AlarmBell() {
  const nav = useNavigate();
  const { data } = useActiveAlarms();
  const open = (data ?? []).filter((a) => !a.ended_at).length;
  const pending = (data ?? []).filter((a) => !a.acked_at).length;
  return (
    <Tooltip title={open ? t('{0} 条告警进行中', [open]) : pending ? t('{0} 条告警待确认', [pending]) : t('温控运行正常')}>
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
  const [pwOpen, setPwOpen] = useState(false);
  // 权限以服务端为准：每分钟刷新一次，管理员调整角色后无需重新登录
  useQuery({ queryKey: ['me'], enabled: !!auth.token, refetchInterval: 60_000,
    queryFn: async () => { const m = await api.get<{ display_name: string; role: string; role_name: string; permissions: string[] }>('/api/v1/auth/me'); auth.setMe(m); return m; } });
  if (!auth.token) return <Navigate to="/login" replace />;
  const guard = (path: string, el: React.ReactNode) => (canRoute(path) ? el
    : <Result status="403" title={t('没有访问权限')} subTitle={t('当前角色「{0}」未分配该功能，请联系管理员在「用户与权限」中调整。', [user?.roleName ?? user?.role])}
      extra={<Button type="primary" onClick={() => nav('/')}>{t('返回首页')}</Button>} />);
  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Layout.Sider width={lang === 'en' ? 276 : 224} collapsible collapsed={collapsed} onCollapse={setCollapsed} className="app-sider" style={{ position: 'sticky', top: 0, height: '100vh' }}>
        <div className="brand">
          <span className="brand-logo">❄</span>{!collapsed && <div><div className="brand-name">{t('冷链智控')}</div><div className="brand-sub">COLD-CHAIN WMS</div></div>}
        </div>
        <div className="sider-menu"><Menu theme="dark" mode="inline" selectedKeys={[loc.pathname]} items={filterMenu(MENU) as MenuProps['items']} onClick={(e) => nav(e.key)} /></div>
      </Layout.Sider>
      <Layout>
        <Layout.Header className={`app-header${dark ? ' dark' : ''}`}>
          <Space size={14}><span className="park">{t('演示冷库园区')}</span><Clock /></Space>
          <Space size={16}>
            <LangSwitch />
            {canRoute('/iot') && <AlarmBell />}
            <ScaleStatusPill />
            <Dropdown menu={{ items: [{ key: 'pw', icon: <KeyOutlined />, label: t('修改密码'), onClick: () => setPwOpen(true) }, { key: 'logout', icon: <LogoutOutlined />, label: t('退出登录'), onClick: () => { auth.clear(); qc.clear(); nav('/login'); } }] }}>
              <Space style={{ cursor: 'pointer' }}>
                <Avatar size="small" icon={<UserOutlined />} style={{ background: '#1062d6' }} />
                <span>{user?.name}</span><span style={{ color: '#94a3b8', fontSize: 14 }}>{t(user?.roleName ?? user?.role ?? '')}</span>
              </Space>
            </Dropdown>
          </Space>
        </Layout.Header>
        <Layout.Content style={{ padding: 16 }} className={dark ? 'content-dark' : 'content-light'} key={loc.pathname}>
          <Routes>
            <Route path="/dashboard" element={guard('/dashboard', <Dashboard />)} />
            <Route path="/inbound" element={guard('/inbound', <InboundWorkbench />)} />
            <Route path="/outbound" element={guard('/outbound', <OutboundWorkbench />)} />
            <Route path="/init" element={guard('/init', <InboundWorkbench key="init" initMode />)} />
            <Route path="/inventory" element={guard('/inventory', <BalancePage />)} />
            <Route path="/heatmap" element={guard('/heatmap', <HeatmapPage />)} />
            <Route path="/iot" element={guard('/iot', <IoTPage />)} />
            <Route path="/audit" element={guard('/audit', <ScaleAuditPage />)} />
            <Route path="/profit" element={guard('/profit', <ProfitPage />)} />
            <Route path="/master" element={<MasterDataPage />} />
            <Route path="/billing" element={guard('/billing', <BillingPage />)} />
            <Route path="/purchase" element={guard('/purchase', <PurchasePage />)} />
            <Route path="/sales" element={guard('/sales', <SalesPage />)} />
            <Route path="/ledger" element={guard('/ledger', <PartnerLedgerPage />)} />
            <Route path="/returns" element={guard('/returns', <ReturnsPage />)} />
            <Route path="/stock-movement" element={guard('/stock-movement', <StockMovementPage />)} />
            <Route path="/users" element={guard('/users', <UsersPage />)} />
            <Route path="*" element={<Navigate to={homePath()} replace />} />
          </Routes>
        </Layout.Content>
        <ChangePassword open={pwOpen} onClose={() => setPwOpen(false)} />
      </Layout>
    </Layout>
  );
}

export function App() {
  return (
    <ConfigProvider locale={lang === 'en' ? enUS : zhCN} theme={antdTheme}>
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
