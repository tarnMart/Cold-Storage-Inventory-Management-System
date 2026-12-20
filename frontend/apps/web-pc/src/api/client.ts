import { lang, t } from '../i18n';
// 统一请求封装：自动带 JWT；过账接口带 X-Idempotency-Key（同一张单据重试复用同一个 key）。
// 可部署在任意路径前缀之后（如反向代理 / 预览网关的 /xxx/8000/）：接口地址按当前页面所在目录拼接，不写死根路径。
/** 后端业务错误：message 为当前语言的提示，code 供界面按类型分支（如 CREDIT_LIMIT） */
export class ApiError extends Error {
  constructor(message: string, public code?: string) { super(message); }
}

/** 浏览器存储不可用（隐私模式、受限 iframe）时退回内存，至少保证本次会话可用 */
const store = (() => {
  try {
    const k = '__wms_probe__';
    localStorage.setItem(k, '1');
    localStorage.removeItem(k);
    return localStorage;
  } catch {
    const m = new Map<string, string>();
    return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), removeItem: (k: string) => void m.delete(k) };
  }
})();

export const auth = {
  get token() { return store.getItem('token') ?? ''; },
  set(token: string, name: string, role: string) {
    store.setItem('token', token);
    store.setItem('user', JSON.stringify({ name, role }));
  },
  clear() { store.removeItem('token'); store.removeItem('user'); store.removeItem('perms'); },
  user(): { name: string; role: string; roleName?: string } | null { return JSON.parse(store.getItem('user') ?? 'null'); },
  /** 当前权限点（登录与 /auth/me 刷新时写入）；仅用于界面裁剪，接口另有强制鉴权 */
  perms(): string[] { return JSON.parse(store.getItem('perms') ?? '[]'); },
  setMe(me: { display_name: string; role: string; role_name: string; permissions: string[] }) {
    store.setItem('user', JSON.stringify({ name: me.display_name, role: me.role, roleName: me.role_name }));
    store.setItem('perms', JSON.stringify(me.permissions));
  },
};

/** 页面所在目录（以 / 结尾）：/ 或 /sandbox/v1/preview/8000/ 等 */
export function basePath(pathname = location.pathname): string {
  if (pathname.endsWith('/')) return pathname;
  return /\.[a-z0-9]+$/i.test(pathname) ? pathname.replace(/[^/]*$/, '') : `${pathname}/`;
}

/** '/api/v1/x' → 当前目录下的 api/v1/x */
export const apiUrl = (path: string) => basePath() + path.replace(/^\//, '');

export const can = (...perms: string[]) => { const mine = auth.perms(); return perms.some((p) => mine.includes(p)); };

async function request<T>(method: string, path: string, body?: unknown, idemKey?: string): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  // 用独立请求头传令牌：网关可能截留 Authorization 头
  if (auth.token) headers['X-Auth-Token'] = auth.token;
  headers['X-Lang'] = lang;
  if (idemKey) headers['X-Idempotency-Key'] = idemKey;
  let res: Response;
  try {
    res = await fetch(apiUrl(path), { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  } catch {
    throw new ApiError(t('网络异常，无法连接服务器'));
  }
  const data = await res.json().catch(() => ({}));
  // 只有本系统判定的未登录才清除登录态；网关 / 代理返回的 401 只提示错误，不把用户踢下线
  if (res.status === 401 && (data.code === 'WMS_AUTH' || res.headers.get('X-WMS-Auth'))) {
    auth.clear();
    location.hash = '#/login';
  }
  if (!res.ok) throw new ApiError(data.error ?? (res.status === 401 ? t('访问被网关拒绝（401），请刷新页面后重试') : t('请求失败 ({0})', [res.status])), data.code);
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body: unknown, idemKey?: string) => request<T>('POST', path, body, idemKey),
  /** 下载文件（带登录令牌与语言头），文件名取 Content-Disposition */
  async download(path: string, fallbackName: string) {
    const res = await fetch(apiUrl(path), { headers: { 'X-Auth-Token': auth.token, 'X-Lang': lang } });
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      throw new ApiError(data.error ?? t('请求失败 ({0})', [res.status]), data.code);
    }
    const cd = res.headers.get('Content-Disposition') ?? '';
    const m = cd.match(/filename\*=UTF-8''([^;]+)/);
    const name = m ? decodeURIComponent(m[1]) : fallbackName;
    const url = URL.createObjectURL(await res.blob());
    const a = document.createElement('a');
    a.href = url; a.download = name; document.body.appendChild(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  },
};

export const newIdemKey = () => crypto.randomUUID();
export type List<T> = { items: T[] };
