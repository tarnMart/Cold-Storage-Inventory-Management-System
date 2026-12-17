export const TEMP_ZONES = {
  DEEP_FREEZE: '深冷 -25℃',
  FROZEN: '冷冻 -18℃',
  CHILLED: '保鲜 0~4℃',
  STAGING: '月台',
} as const;
export type TempZone = keyof typeof TEMP_ZONES;

export const WEIGHT_SOURCE = { SCALE_AUTO: '地磅直读', MANUAL_INPUT: '人工手输', SYSTEM_CALC: '系统计算' } as const;
export type WeightSource = keyof typeof WEIGHT_SOURCE;

export const TX_TYPES = {
  INBOUND: '入库',
  INIT_INVENTORY: '期初建账',
  OUTBOUND: '出库',
  MOVE: '移库',
  CYCLE_ADJUST: '盘点调整',
  SHRINKAGE_AUTO: '自然干耗核销',
  DAMAGE: '货损',
} as const;
