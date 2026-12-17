// 地磅仪表串口帧解析（纯函数，无浏览器依赖，可在 PDA/Tauri 复用）。
// 支持：
//  1) 通用 ASCII：  "ST,GS,+0001245.50kg" / "US,NT,+  12.5 kg" / "+001245"
//  2) 耀华 XK3190-A9 连续方式：'=' 开头、数字逆序，如 "=05.4210" 表示 0124.50
export interface ParsedFrame {
  weightKg: string;
  /** 仪表自带的稳定标志；无标志时为 undefined，由 StabilityDetector 判定 */
  stableFlag?: boolean;
}

const NUM = /([+-])?\s*(\d+(?:\.\d+)?)/;

function normalize(sign: string | undefined, digits: string): string {
  const [int, frac = ''] = digits.split('.');
  const i = int.replace(/^0+(?=\d)/, '');
  const s = frac ? `${i}.${frac}` : i;
  return sign === '-' && /[1-9]/.test(s) ? `-${s}` : s;
}

export function parseScaleFrame(raw: string): ParsedFrame | null {
  const line = raw.trim();
  if (!line) return null;
  if (line.startsWith('=')) {
    const body = line.slice(1).trim();
    const m = body.match(/^(\d+(?:\.\d+)?)([+-])?$/);
    if (!m) return null;
    return { weightKg: normalize(m[2], m[1].split('').reverse().join('')) };
  }
  const m = line.match(NUM);
  if (!m) return null;
  const upper = line.toUpperCase();
  const stableFlag = upper.startsWith('ST') ? true : upper.startsWith('US') ? false : undefined;
  return { weightKg: normalize(m[1], m[2]), stableFlag };
}

/** 拆分串口流：返回完整帧与剩余缓冲 */
export function splitFrames(buffer: string): { frames: string[]; rest: string } {
  const parts = buffer.split(/\r\n|\r|\n|(?==)/);
  const rest = parts.pop() ?? '';
  return { frames: parts.filter(Boolean), rest };
}

/** 连续 N 帧读数完全一致视为稳定（仪表给了 ST/US 标志时以标志为准） */
export class StabilityDetector {
  private frames: string[] = [];
  constructor(private readonly window = 5) {}
  push(f: ParsedFrame): boolean {
    this.frames = [...this.frames.slice(-(this.window - 1)), f.weightKg];
    if (f.stableFlag !== undefined) return f.stableFlag;
    return this.frames.length === this.window && this.frames.every((v) => v === f.weightKg);
  }
  reset() {
    this.frames = [];
  }
}
