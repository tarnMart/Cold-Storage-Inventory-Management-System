// 浏览器打印模板（拣货单、对账单等 A4/连续纸单据）。所有动态内容必须经 esc() 转义后再拼进 HTML。
export const esc = (v: unknown) =>
  String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);

const BASE_CSS = `
  body { font-family: "PingFang SC","Microsoft YaHei",sans-serif; font-size: 12px; color: #111; margin: 16px; }
  h1 { font-size: 18px; text-align: center; margin: 0 0 8px; }
  .meta { display: flex; flex-wrap: wrap; gap: 4px 24px; margin-bottom: 8px; }
  table { width: 100%; border-collapse: collapse; }
  th, td { border: 1px solid #333; padding: 4px 6px; text-align: left; }
  th { background: #f0f0f0; }
  td.num { text-align: right; font-family: Consolas, monospace; }
  .sign { display: flex; justify-content: space-between; margin-top: 28px; }
  .total { text-align: right; font-size: 14px; font-weight: 600; margin-top: 8px; }
  @page { margin: 10mm; }
`;

export function printHtml(title: string, bodyHtml: string) {
  const w = window.open('', '_blank', 'width=900,height=700');
  if (!w) return false;
  w.document.write(`<!doctype html><html><head><meta charset="utf-8"><title>${esc(title)}</title><style>${BASE_CSS}</style></head><body>${bodyHtml}</body></html>`);
  w.document.close();
  w.focus();
  setTimeout(() => w.print(), 200);
  return true;
}
