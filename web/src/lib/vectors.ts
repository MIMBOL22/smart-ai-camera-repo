export interface Vec3 {
  x: number;
  y: number;
  zoom: number;
}

export type DirectionId = 'N' | 'NE' | 'E' | 'SE' | 'S' | 'SW' | 'W' | 'NW';

export interface Direction {
  id: DirectionId;
  label: string;
  x: number;
  y: number;
  /** Arrow rotation in degrees (0 = up). */
  rotation: number;
}

const D = Math.SQRT1_2;

export const DIRECTIONS: readonly Direction[] = [
  { id: 'NW', label: 'Вверх-влево', x: -D, y: D, rotation: -45 },
  { id: 'N', label: 'Вверх', x: 0, y: 1, rotation: 0 },
  { id: 'NE', label: 'Вверх-вправо', x: D, y: D, rotation: 45 },
  { id: 'W', label: 'Влево', x: -1, y: 0, rotation: -90 },
  { id: 'E', label: 'Вправо', x: 1, y: 0, rotation: 90 },
  { id: 'SW', label: 'Вниз-влево', x: -D, y: -D, rotation: -135 },
  { id: 'S', label: 'Вниз', x: 0, y: -1, rotation: 180 },
  { id: 'SE', label: 'Вниз-вправо', x: D, y: -D, rotation: 135 },
];

export const ZOOM_IN: Vec3 = { x: 0, y: 0, zoom: 1 };
export const ZOOM_OUT: Vec3 = { x: 0, y: 0, zoom: -1 };

export const MIN_SPEED = 0.1;
export const MAX_SPEED = 1;
export const DEFAULT_SPEED = 0.6;

function round3(value: number): number {
  const rounded = Math.round(value * 1000) / 1000;
  return Object.is(rounded, -0) ? 0 : rounded;
}

export function clampSpeed(value: number): number {
  if (Number.isNaN(value)) return DEFAULT_SPEED;
  return Math.min(MAX_SPEED, Math.max(MIN_SPEED, value));
}

/**
 * Sums active unit vectors, normalizes pan/tilt to at most length 1, clamps
 * zoom to [-1, 1] and scales everything by speed. The result is the velocity
 * vector sent to the backend.
 */
export function combineVectors(active: Iterable<Vec3>, speed: number): Vec3 {
  let x = 0;
  let y = 0;
  let zoom = 0;
  for (const v of active) {
    x += v.x;
    y += v.y;
    zoom += v.zoom;
  }
  const length = Math.hypot(x, y);
  if (length > 1) {
    x /= length;
    y /= length;
  }
  zoom = Math.max(-1, Math.min(1, zoom));
  const s = clampSpeed(speed);
  return { x: round3(x * s), y: round3(y * s), zoom: round3(zoom * s) };
}

export function formatMode(mode: string): string {
  switch (mode) {
    case 'rtsp':
      return 'Поток RTSP';
    case 'snapshot':
      return 'Резервные снимки';
    case 'starting':
    case 'idle':
      return 'Запуск…';
    default:
      return 'Нет связи';
  }
}
