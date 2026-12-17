import { create } from 'zustand';

// 仅存客户端上下文：地磅实时读数与外设连接状态（服务端数据交给 TanStack Query）。
interface DockState {
  scaleConnected: boolean;
  simulated: boolean;
  weightKg: string;
  stable: boolean;
  setReading: (weightKg: string, stable: boolean) => void;
  setConnected: (v: boolean) => void;
  setSimulated: (v: boolean) => void;
}

export const useDock = create<DockState>((set) => ({
  scaleConnected: false,
  simulated: false,
  weightKg: '0',
  stable: false,
  setReading: (weightKg, stable) => set({ weightKg, stable }),
  setConnected: (scaleConnected) => set({ scaleConnected }),
  setSimulated: (simulated) => set({ simulated }),
}));
