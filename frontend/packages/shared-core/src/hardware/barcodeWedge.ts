// USB/2.4G 扫码枪是"键盘楔"设备：字符间隔 < 30ms 连发并以 Enter 结尾。
// 该检测器区分扫码与人手输入（人手间隔通常 > 80ms）。
export class BarcodeDetector {
  private buf = '';
  private last = 0;
  constructor(
    private readonly onScan: (code: string) => void,
    private readonly maxGapMs = 30,
    private readonly minLength = 4,
  ) {}

  /** 返回 true 表示该按键属于扫码流，调用方应 preventDefault */
  feed(key: string, now: number): boolean {
    const gap = now - this.last;
    this.last = now;
    if (key === 'Enter') {
      const code = this.buf;
      this.buf = '';
      if (code.length >= this.minLength && gap <= this.maxGapMs * 3) {
        this.onScan(code);
        return true;
      }
      return false;
    }
    if (key.length !== 1) return false;
    if (gap > this.maxGapMs) this.buf = '';
    this.buf += key;
    return this.buf.length > 1;
  }
}
