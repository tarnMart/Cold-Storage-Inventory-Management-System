// 所有重量/金额计算统一走 decimal.js；对外一律用字符串传值，禁止 Number 浮点。
import Decimal from 'decimal.js';

export type Dec = Decimal.Value;
/** 容错构造：空值/非法输入（如误敲空格、字母）视为 0，避免界面计算抛异常；入参校验由表单/后端负责 */
export const D = (v: Dec | null | undefined): Decimal => {
  if (v === null || v === undefined) return new Decimal(0);
  const s = typeof v === 'string' ? v.trim() : v;
  if (s === '') return new Decimal(0);
  try { return new Decimal(s); } catch { return new Decimal(0); }
};

/** 是否为合法的非负数字字符串 */
export const isNumeric = (v: unknown): boolean => typeof v === 'string' ? /^\s*\d+(\.\d+)?\s*$/.test(v) : typeof v === 'number' && Number.isFinite(v);

/** 净重 = 毛重 - 托盘皮重 - 件数×单件皮重，保留 3 位 */
export function netWeight(gross: Dec, qty: number, unitTare: Dec, palletTare: Dec = 0): string {
  return D(gross).minus(D(palletTare)).minus(D(unitTare).times(qty)).toDecimalPlaces(3).toFixed(3);
}

/** 实测均重偏离标准件重百分比（带符号，2 位） */
export function deviationPct(net: Dec, qty: number, stdUnitWeight: Dec): string {
  if (qty <= 0 || D(stdUnitWeight).isZero()) return '0.00';
  return D(net).div(qty).minus(D(stdUnitWeight)).div(D(stdUnitWeight)).times(100).toDecimalPlaces(2).toFixed(2);
}

export function exceedsTolerance(net: Dec, qty: number, stdUnitWeight: Dec, tolerancePct: Dec): boolean {
  return D(deviationPct(net, qty, stdUnitWeight)).abs().greaterThan(D(tolerancePct));
}

export function sum(values: Dec[], dp = 3): string {
  return values.reduce<Decimal>((a, v) => a.plus(D(v)), new Decimal(0)).toFixed(dp);
}

/** 金额 = 实重 × 单价，保留 2 位 */
export function amount(weightKg: Dec, unitPrice: Dec): string {
  return D(weightKg).times(D(unitPrice)).toDecimalPlaces(2).toFixed(2);
}

export const kgToTon = (kg: Dec) => D(kg).div(1000).toDecimalPlaces(3).toFixed(3);
