// 演示/培训用模拟地磅：没有串口硬件时生成"抖动→稳定"的读数，走与真实地磅相同的 useDock 通道。
import { useDock } from '../stores/dock';

let timer: number | undefined;
let target = 0;
let ticks = 0;

export const scaleSim = {
  running: () => timer !== undefined,
  /** 放上新货：目标重量 kg（默认随机 900~1600） */
  load(kg?: number) {
    target = kg ?? Math.round((900 + Math.random() * 700) * 2) / 2;
    ticks = 0;
  },
  start() {
    if (timer !== undefined) return;
    useDock.getState().setConnected(true);
    this.load();
    timer = window.setInterval(() => {
      ticks++;
      const settling = ticks < 12;
      const v = settling ? target + (Math.random() - 0.5) * 30 * (1 - ticks / 12) : target;
      useDock.getState().setReading((Math.round(v * 2) / 2).toFixed(1), !settling);
    }, 150);
  },
  stop() {
    window.clearInterval(timer);
    timer = undefined;
    useDock.getState().setConnected(false);
    useDock.getState().setReading('0', false);
  },
};
