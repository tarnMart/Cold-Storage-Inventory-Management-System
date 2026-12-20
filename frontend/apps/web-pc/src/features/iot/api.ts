import { useQuery } from '@tanstack/react-query';
import { api, type List } from '../../api/client';
import { t } from '../../i18n';

export interface IoTRoom {
  id: number; room_code: string; room_name: string; temp_zone: string; min_temp_c: string; max_temp_c: string; alarm_tolerance_c: string;
  alarm_sustain_min: number; door_alarm_min: number; last_at: string | null; temp_c: string | null; humidity_pct: string | null; door_open: boolean | null;
  min_24h: string | null; max_24h: string | null; avg_24h: string | null; door_min_24h: number | null; active_alarms: number; active_types: string | null;
  sensor_code: string | null; last_seen_at: string | null; online: boolean | null; meter_code: string | null;
}
export interface Alarm {
  id: number; alarm_type: string; room_id: number | null; room_name: string; device_code: string | null; started_at: string; ended_at: string | null;
  threshold_c: string | null; peak_value: string | null; duration_min: number; acked_at: string | null; acked_by: string | null; ack_note: string | null; notified_at: string | null;
}

export const ALARM: Record<string, { label: string; color: string }> = {
  OVER_TEMP: { label: t('超温'), color: 'red' }, UNDER_TEMP: { label: t('低温'), color: 'geekblue' }, DOOR_OPEN: { label: t('门未关'), color: 'orange' }, OFFLINE: { label: t('设备离线'), color: 'default' },
};

/** 进行中或待确认的告警：顶栏铃铛与温控页共用，30 秒轮询 */
export const useActiveAlarms = () => useQuery({
  queryKey: ['iot-alarms', 'active'], queryFn: () => api.get<List<Alarm>>('/api/v1/iot/alarms?active=1'), select: (d) => d.items, refetchInterval: 30_000,
});

export const useIoTRooms = () => useQuery({
  queryKey: ['iot-rooms'], queryFn: () => api.get<List<IoTRoom>>('/api/v1/iot/rooms'), select: (d) => d.items, refetchInterval: 30_000,
});

/** 温度状态：在设定区间内 / 容差带 / 超限 */
export function tempLevel(r: Pick<IoTRoom, 'temp_c' | 'min_temp_c' | 'max_temp_c' | 'alarm_tolerance_c'>): 'ok' | 'warn' | 'alarm' | 'none' {
  if (r.temp_c == null) return 'none';
  const tx = Number(r.temp_c), lo = Number(r.min_temp_c), hi = Number(r.max_temp_c), tol = Number(r.alarm_tolerance_c);
  if (tx > hi + tol || tx < lo - tol) return 'alarm';
  if (tx > hi || tx < lo) return 'warn';
  return 'ok';
}
export const LEVEL_COLOR = { ok: '#16a34a', warn: '#d97706', alarm: '#dc2626', none: '#94a3b8' };
