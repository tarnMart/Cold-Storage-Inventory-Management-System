import { useEffect, useRef } from 'react';
import * as echarts from 'echarts/core';
import { BarChart, GaugeChart, LineChart, PieChart, ScatterChart } from 'echarts/charts';
import { GridComponent, LegendComponent, MarkAreaComponent, MarkLineComponent, TooltipComponent } from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';

echarts.use([BarChart, GaugeChart, LineChart, PieChart, ScatterChart, GridComponent, LegendComponent, MarkAreaComponent, MarkLineComponent, TooltipComponent, CanvasRenderer]);
export { echarts };
export type EOption = echarts.EChartsCoreOption;

const MIN_FONT = 14;
const TEXT_KEYS = new Set(['axisLabel', 'label', 'nameTextStyle', 'textStyle', 'subtextStyle', 'detail', 'title']);

/**
 * 全站文字不低于 14px：ECharts 的坐标轴、图例、标签各自默认 12px，根级 textStyle 管不到它们。
 * 这里对选项里所有文字样式对象补上 / 抬高字号（跳过 data 数组，避免遍历大量数据点）。
 */
export function withMinFont<T>(o: T, key = ''): T {
  if (key === '' && o && typeof o === 'object' && !Array.isArray(o)) {
    const r = { ...(o as Record<string, unknown>) };
    r.textStyle = { fontSize: MIN_FONT, ...(r.textStyle as object) };
    for (const k of ['xAxis', 'yAxis', 'legend', 'tooltip']) {
      const sub = (x: unknown) => (x && typeof x === 'object' ? { ...(x as object), [k.endsWith('Axis') ? 'axisLabel' : 'textStyle']: { ...((x as Record<string, object>)[k.endsWith('Axis') ? 'axisLabel' : 'textStyle'] ?? {}) } } : x);
      if (r[k]) r[k] = Array.isArray(r[k]) ? (r[k] as unknown[]).map(sub) : sub(r[k]);
    }
    return withMinFont(r, '_root') as T;
  }
  if (Array.isArray(o)) return o.map((x) => withMinFont(x, key)) as T;
  if (!o || typeof o !== 'object' || (o as object).constructor !== Object) return o;
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(o as Record<string, unknown>)) out[k] = k === 'data' ? v : withMinFont(v, k);
  if (TEXT_KEYS.has(key) && (typeof out.fontSize !== 'number' || out.fontSize < MIN_FONT)) out.fontSize = Math.max(MIN_FONT, Number(out.fontSize) || 0);
  return out as T;
}

/** 轻量 ECharts 封装：按需引入、容器尺寸变化自动 resize、卸载时释放 */
export function EChart({ option, height = 260 }: { option: EOption; height?: number | string }) {
  const el = useRef<HTMLDivElement>(null);
  const chart = useRef<echarts.ECharts | null>(null);
  useEffect(() => {
    chart.current = echarts.init(el.current!, undefined, { renderer: 'canvas' });
    const ro = new ResizeObserver(() => chart.current?.resize());
    ro.observe(el.current!);
    return () => { ro.disconnect(); chart.current?.dispose(); };
  }, []);
  useEffect(() => { chart.current?.setOption(withMinFont(option), true); }, [option]);
  return <div ref={el} style={{ width: '100%', height }} />;
}
