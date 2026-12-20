import { can } from '../api/client';

/** 路由 → 所需权限（任一即可）。菜单、路由守卫、登录落地页共用 */
export const ROUTE_PERMS: Record<string, string[]> = {
  '/dashboard': ['dashboard.view'],
  '/inbound': ['inbound.receive'],
  '/outbound': ['outbound.allocate', 'outbound.ship'],
  '/init': ['inbound.init'],
  '/inventory': ['inventory.view'],
  '/heatmap': ['inventory.view'],
  '/iot': ['iot.view'],
  '/audit': ['audit.view'],
  '/profit': ['profit.view'],
  '/billing': ['billing.view'],
  '/purchase': ['purchase.view'],
  '/sales': ['sales.view'],
  '/ledger': ['partner_ar.view', 'partner_ap.view'],
  '/stock-movement': ['inventory.view'],
  '/returns': ['sales.view', 'purchase.view', 'inbound.receive', 'outbound.ship', 'return.qc'],
  '/master': [], // 基础资料登录即可查看，维护按钮另按权限显示
  '/users': ['sys.user', 'sys.role'],
};

export const canRoute = (path: string) => { const p = ROUTE_PERMS[path]; return !p || p.length === 0 || can(...p); };

/** 登录后落地页：按作业优先级取第一个有权限的页面 */
export const homePath = () => ['/dashboard', '/inbound', '/outbound', '/sales', '/purchase', '/ledger', '/returns', '/inventory', '/billing', '/master'].find(canRoute) ?? '/master';
