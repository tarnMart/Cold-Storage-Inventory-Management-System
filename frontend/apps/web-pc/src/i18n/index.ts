// 多语言：以中文原文为键，英文见 en.ts；中文环境原样返回。
// 切换语言整页刷新，模块级常量（状态名、菜单等）也随之生效。
import { en } from './en';

export type Lang = 'zh' | 'en';
const KEY = 'lang';

function read(): string | null {
  try { return localStorage.getItem(KEY); } catch { return null; }
}

function detect(): Lang {
  const saved = read();
  if (saved === 'zh' || saved === 'en') return saved;
  return typeof navigator !== 'undefined' && /^zh/i.test(navigator.language) ? 'zh' : 'en';
}

export const lang: Lang = detect();
/** toLocaleString / Intl 使用的区域 */
export const locale = lang === 'en' ? 'en-US' : 'zh-CN';

type Vars = Record<string, unknown> | unknown[];

/** t('已发 {0} 件', [n])：先按语言取文案，再替换 {0}/{name} 占位 */
export function t(text: string, vars?: Vars): string {
  let out = lang === 'en' ? en[text] ?? text : text;
  if (vars) out = out.replace(/\{(\w+)\}/g, (m, k: string) => {
    const v = (vars as Record<string, unknown>)[k];
    return v === undefined ? m : String(v);
  });
  return out;
}

export function setLang(l: Lang) {
  try { localStorage.setItem(KEY, l); } catch { /* 存储不可用时仅本次生效 */ }
  location.reload();
}

/** 金额 / 数字格式化统一走当前区域 */
export const fmtNum = (v: number, minFrac = 0, maxFrac = minFrac) =>
  v.toLocaleString(locale, { minimumFractionDigits: minFrac, maximumFractionDigits: maxFrac });
