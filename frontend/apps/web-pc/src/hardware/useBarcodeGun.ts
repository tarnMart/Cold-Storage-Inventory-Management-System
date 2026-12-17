import { useEffect, useRef } from 'react';
import { BarcodeDetector } from '@cold/shared-core';

/** 全局监听扫码枪；扫码流按键会被拦截，不会写进当前聚焦的输入框 */
export function useBarcodeGun(onScan: (code: string) => void) {
  const cb = useRef(onScan);
  cb.current = onScan;
  useEffect(() => {
    const det = new BarcodeDetector((c) => cb.current(c));
    const h = (e: KeyboardEvent) => {
      if (det.feed(e.key, e.timeStamp)) {
        e.preventDefault();
        e.stopPropagation();
      }
    };
    window.addEventListener('keydown', h, true);
    return () => window.removeEventListener('keydown', h, true);
  }, []);
}
