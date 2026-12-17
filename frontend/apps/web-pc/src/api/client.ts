// 统一请求封装：自动带 JWT；过账接口带 X-Idempotency-Key（同一张单据重试复用同一个 key）。
export class ApiError extends Error {}

export const auth = {
  get token() { return localStorage.getItem('token') ?? ''; },
  set(token: string, name: string, role: string) {
    localStorage.setItem('token', token);
    localStorage.setItem('user', JSON.stringify({ name, role }));
  },
  clear() { localStorage.removeItem('token'); localStorage.removeItem('user'); },
  user(): { name: string; role: string } | null { return JSON.parse(localStorage.getItem('user') ?? 'null'); },
};

async function request<T>(method: string, path: string, body?: unknown, idemKey?: string): Promise<T> {
  const headers: Record<string, string> = { 'Content-Type': 'application/json' };
  if (auth.token) headers.Authorization = `Bearer ${auth.token}`;
  if (idemKey) headers['X-Idempotency-Key'] = idemKey;
  const res = await fetch(path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  if (res.status === 401) {
    auth.clear();
    location.hash = '#/login';
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(data.error ?? `请求失败 (${res.status})`);
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>('GET', path),
  post: <T>(path: string, body: unknown, idemKey?: string) => request<T>('POST', path, body, idemKey),
};

export const newIdemKey = () => crypto.randomUUID();
export type List<T> = { items: T[] };
