import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App } from 'antd';
import { api, newIdemKey, type List } from './client';
import type { Location, Owner, Partner, Sku } from './types';
import { t } from '../i18n';

export const useOwners = (all = false) =>
  useQuery({ queryKey: ['owners', all], queryFn: () => api.get<List<Owner>>(`/api/v1/master/owners${all ? '?all=1' : ''}`), select: (d) => d.items });
export const useSkus = (ownerId?: number) =>
  useQuery({ queryKey: ['skus', ownerId], enabled: ownerId !== undefined, queryFn: () => api.get<List<Sku>>(`/api/v1/master/skus?owner_id=${ownerId}`),
    select: (d) => d.items });
/** 作业页只用启用中的商品 */
export const useActiveSkus = (ownerId?: number) => {
  const q = useSkus(ownerId);
  return { ...q, data: q.data?.filter((s) => s.status !== 2) };
};
export const useLocations = () => useQuery({ queryKey: ['locations'], queryFn: () => api.get<List<Location>>('/api/v1/master/locations'), select: (d) => d.items });

/** 往来单位：type=SUPPLIER 时含"既是供应商又是客户" */
export const usePartners = (type = '') =>
  useQuery({ queryKey: ['partners', type], queryFn: () => api.get<List<Partner>>(`/api/v1/master/partners?type=${type}`), select: (d) => d.items });

/** 写操作统一封装：成功提示 + 失效相关缓存；idem=true 时带幂等键 */
export function useSave<Req, Resp = unknown>(path: string, invalidate: string[], okMsg = t('已保存'), idem = false) {
  const qc = useQueryClient();
  const { message } = App.useApp();
  return useMutation({
    mutationFn: (body: Req) => api.post<Resp>(path, body, idem ? newIdemKey() : undefined),
    onSuccess: () => { message.success(okMsg); invalidate.forEach((k) => qc.invalidateQueries({ queryKey: [k] })); },
    onError: (e: Error) => { message.error(e.message); },
  });
}
