import { t } from '../i18n';
// 本地静默打印桥客户端：默认 POST 到 http://127.0.0.1:17890（园区自行部署的打印桥，下发 TSPL/ESC-P）。
// 桥不可用时降级为浏览器打印，保证不卡单。
const BRIDGE = import.meta.env.VITE_PRINT_BRIDGE ?? 'http://127.0.0.1:17890';

export interface PalletLabel { lpn: string; batchNo: string; skuName: string; expDate: string; qty: number; netKg: string }

// TSPL 字符串参数不可含双引号/换行，否则可注入打印指令
const esc = (v: string | number) => String(v).replace(/["\r\n]/g, ' ');

function tspl(l: PalletLabel) {
  return [
    'SIZE 100 mm,150 mm', 'GAP 3 mm,0', 'CLS',
    `TEXT 40,40,"TSS24.BF2",0,2,2,"${esc(l.skuName)}"`,
    `BARCODE 40,140,"128",160,1,0,3,3,"${esc(l.lpn)}"`,
    t('TEXT 40,360,"TSS24.BF2",0,1,1,"批次 {0}"', [esc(l.batchNo)]),
    t('TEXT 40,410,"TSS24.BF2",0,1,1,"到期 {0}"', [esc(l.expDate)]),
    t('TEXT 40,460,"TSS24.BF2",0,2,2,"{0}件 {1}kg"', [esc(l.qty), esc(l.netKg)]),
    'PRINT 1,1',
  ].join('\n');
}

export async function printPalletLabels(labels: PalletLabel[]): Promise<'bridge' | 'browser'> {
  try {
    const res = await fetch(`${BRIDGE}/print/tspl`, { method: 'POST', body: labels.map(tspl).join('\n') });
    if (!res.ok) throw new Error();
    return 'bridge';
  } catch {
    const w = window.open('', '_blank', 'width=480,height=640');
    if (w) {
      w.document.body.innerText = labels.map((l) => t('{0}\n{1}\n{2}  到期 {3}\n{4}件 {5}kg', [l.lpn, l.skuName, esc(l.batchNo), esc(l.expDate), esc(l.qty), esc(l.netKg)])).join('\n\n------\n\n');
      w.print();
    }
    return 'browser';
  }
}
