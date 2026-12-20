// Web Serial 直连地磅。页面不直接碰 navigator.serial，只用本适配器 + useDock 读数。
import { StabilityDetector, parseScaleFrame, splitFrames } from '@cold/shared-core';
import { useDock } from '../stores/dock';
import { t } from '../i18n';

export class WebSerialScaleAdapter {
  private port: SerialPort | null = null;
  private reader: ReadableStreamDefaultReader<string> | null = null;
  private stability = new StabilityDetector(5);

  static supported() { return 'serial' in navigator; }
  isOpen() { return this.port !== null; }

  async connect(baudRate = 9600) {
    if (!WebSerialScaleAdapter.supported()) throw new Error(t('当前浏览器不支持 Web Serial，请使用 Chrome / Edge'));
    const ports = await navigator.serial.getPorts();
    this.port = ports[0] ?? (await navigator.serial.requestPort());
    await this.port.open({ baudRate, dataBits: 8, stopBits: 1, parity: 'none' });
    useDock.getState().setConnected(true);
    void this.loop();
  }

  private async loop() {
    const decoder = new TextDecoderStream();
    void this.port!.readable!.pipeTo(decoder.writable as WritableStream<Uint8Array>).catch(() => {});
    this.reader = decoder.readable.getReader();
    let buffer = '';
    try {
      for (;;) {
        const { value, done } = await this.reader.read();
        if (done) break;
        const { frames, rest } = splitFrames(buffer + value);
        buffer = rest.slice(-256);
        for (const raw of frames) {
          const f = parseScaleFrame(raw);
          if (f) useDock.getState().setReading(f.weightKg, this.stability.push(f));
        }
      }
    } finally {
      useDock.getState().setConnected(false);
    }
  }

  async disconnect() {
    await this.reader?.cancel().catch(() => {});
    await this.port?.close().catch(() => {});
    this.port = null;
    this.stability.reset();
    useDock.getState().setConnected(false);
  }
}

export const scale = new WebSerialScaleAdapter();
