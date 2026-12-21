import { describe, expect, it } from 'vitest';
import { DIRECTIONS, clampSpeed, combineVectors, formatMode } from './vectors';

const N = { x: 0, y: 1, zoom: 0 };
const E = { x: 1, y: 0, zoom: 0 };
const NE = { x: Math.SQRT1_2, y: Math.SQRT1_2, zoom: 0 };
const ZOOM_IN = { x: 0, y: 0, zoom: 1 };
const ZOOM_OUT = { x: 0, y: 0, zoom: -1 };

describe('DIRECTIONS', () => {
  it('contains eight unit directions with unique ids', () => {
    expect(DIRECTIONS).toHaveLength(8);
    expect(new Set(DIRECTIONS.map((d) => d.id)).size).toBe(8);
    for (const d of DIRECTIONS) {
      const len = Math.hypot(d.x, d.y);
      expect(len).toBeCloseTo(1, 6);
    }
  });
});

describe('combineVectors', () => {
  it('scales a single direction by speed', () => {
    expect(combineVectors([N], 0.6)).toEqual({ x: 0, y: 0.6, zoom: 0 });
  });

  it('keeps a diagonal at unit length', () => {
    const v = combineVectors([NE], 1);
    expect(v.x).toBeCloseTo(0.707, 3);
    expect(v.y).toBeCloseTo(0.707, 3);
  });

  it('normalizes summed pan directions to a unit vector', () => {
    const v = combineVectors([N, E], 1);
    expect(Math.hypot(v.x, v.y)).toBeCloseTo(1, 3);
    expect(v.x).toBeCloseTo(0.707, 3);
    expect(v.y).toBeCloseTo(0.707, 3);
  });

  it('cancels opposite zoom directions', () => {
    expect(combineVectors([ZOOM_IN, ZOOM_OUT], 0.8)).toEqual({ x: 0, y: 0, zoom: 0 });
  });

  it('clamps zoom to [-1, 1] before applying speed', () => {
    expect(combineVectors([ZOOM_IN, ZOOM_IN], 0.5).zoom).toBe(0.5);
    expect(combineVectors([ZOOM_OUT, ZOOM_OUT], 0.5).zoom).toBe(-0.5);
  });

  it('zeroes the vector when no input is held', () => {
    expect(combineVectors([], 0.8)).toEqual({ x: 0, y: 0, zoom: 0 });
  });
});

describe('clampSpeed', () => {
  it('clamps to [0.1, 1]', () => {
    expect(clampSpeed(0.01)).toBe(0.1);
    expect(clampSpeed(5)).toBe(1);
    expect(clampSpeed(0.55)).toBe(0.55);
  });

  it('falls back to 0.6 for non-finite input', () => {
    expect(clampSpeed(Number.NaN)).toBe(0.6);
    expect(clampSpeed(Number.POSITIVE_INFINITY)).toBe(1);
  });
});

describe('formatMode', () => {
  it('maps backend modes to Russian labels', () => {
    expect(formatMode('rtsp')).toBe('Поток RTSP');
    expect(formatMode('snapshot')).toBe('Резервные снимки');
    expect(formatMode('starting')).toBe('Запуск…');
    expect(formatMode('idle')).toBe('Запуск…');
    expect(formatMode('offline')).toBe('Нет связи');
    expect(formatMode('something-else')).toBe('Нет связи');
  });
});
