import { describe, expect, it } from 'vitest';
import { D, isNumeric, BarcodeDetector, StabilityDetector, deviationPct, exceedsTolerance, netWeight, parseScaleFrame, splitFrames, sum } from './index';

describe('weight math', () => {
  it('net weight without float error', () => {
    expect(netWeight('1530', 60, '0.5', '25')).toBe('1475.000');
    expect(sum(['0.1', '0.2'])).toBe('0.300');
  });
  it('tolerance', () => {
    expect(deviationPct('1320', 50, '25')).toBe('5.60');
    expect(exceedsTolerance('1320', 50, '25', '5')).toBe(true);
    expect(exceedsTolerance('1250', 50, '25', '5')).toBe(false);
  });
});

describe('input tolerance', () => {
  it('garbage input never throws', () => {
    expect(D(' ').toFixed(0)).toBe('0');
    expect(D('12a').toFixed(0)).toBe('0');
    expect(netWeight(' ', 10, '0.5', '')).toBe('-5.000');
    expect(isNumeric(' 12.5 ')).toBe(true);
    expect(isNumeric('1e3')).toBe(false);
    expect(isNumeric('-3')).toBe(false);
  });
});

describe('scale frames', () => {
  it('ascii with flags', () => {
    expect(parseScaleFrame('ST,GS,+0001245.50kg')).toEqual({ weightKg: '1245.50', stableFlag: true });
    expect(parseScaleFrame('US,GS,+0000012.5kg')?.stableFlag).toBe(false);
    expect(parseScaleFrame('+001245')).toEqual({ weightKg: '1245', stableFlag: undefined });
    expect(parseScaleFrame('-000.00')?.weightKg).toBe('0.00');
  });
  it('XK3190 reversed', () => {
    expect(parseScaleFrame('=05.4210')?.weightKg).toBe('124.50');
  });
  it('split stream', () => {
    expect(splitFrames('=05.4210=05.42')).toEqual({ frames: ['=05.4210'], rest: '=05.42' });
    expect(splitFrames('+1\r\n+2\r\n+3')).toEqual({ frames: ['+1', '+2'], rest: '+3' });
  });
  it('stability', () => {
    const s = new StabilityDetector(3);
    expect(s.push({ weightKg: '1' })).toBe(false);
    expect(s.push({ weightKg: '1' })).toBe(false);
    expect(s.push({ weightKg: '1' })).toBe(true);
    expect(s.push({ weightKg: '2' })).toBe(false);
  });
});

describe('barcode wedge', () => {
  it('fast keys = scan, slow keys = human', () => {
    const got: string[] = [];
    const d = new BarcodeDetector((c) => got.push(c));
    let t = 1000;
    for (const k of 'LPN-A01') d.feed(k, (t += 10));
    d.feed('Enter', (t += 10));
    for (const k of '1234') d.feed(k, (t += 150));
    d.feed('Enter', (t += 150));
    expect(got).toEqual(['LPN-A01']);
  });
});

describe('zero is not positive', () => {
  it('guards against decimal.js isPositive(0) === true', () => {
    expect(D('').greaterThan(0)).toBe(false);
    expect(D('0.001').greaterThan(0)).toBe(true);
  });
});
