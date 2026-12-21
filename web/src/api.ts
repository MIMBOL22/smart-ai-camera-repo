import type { Vec3 } from './lib/vectors';

export interface CameraStatus {
  host: string;
  manufacturer: string;
  model: string;
  firmware: string;
  serial: string;
}

export interface VideoStatus {
  configured_mode: string;
  mode: string;
  fps: number;
  viewers: number;
  last_frame_age_ms: number | null;
  error: string;
}

export interface PtzView {
  pan: number;
  tilt: number;
  zoom: number;
  moving: boolean;
  telemetry: boolean;
  error: string;
}

export interface Status {
  camera: CameraStatus;
  video: VideoStatus;
  ptz: PtzView;
}

export function describeError(error: unknown): string {
  if (error instanceof DOMException && error.name === 'AbortError') return 'запрос отменён';
  if (error instanceof TypeError) return 'нет связи с сервером';
  if (error instanceof Error && error.message) return error.message;
  return 'неизвестная ошибка';
}

async function readError(response: Response): Promise<string> {
  try {
    const data: unknown = await response.json();
    if (data && typeof data === 'object' && 'error' in data) {
      const message = (data as { error?: unknown }).error;
      if (typeof message === 'string' && message.length > 0) return message;
    }
  } catch {
    // Body is not JSON; fall back to the HTTP status.
  }
  return `HTTP ${response.status}`;
}

async function ensureOk(response: Response): Promise<void> {
  if (!response.ok) throw new Error(await readError(response));
}

export async function fetchStatus(signal?: AbortSignal): Promise<Status> {
  const response = await fetch('/api/status', {
    signal,
    cache: 'no-store',
    headers: { Accept: 'application/json' },
  });
  await ensureOk(response);
  return (await response.json()) as Status;
}

async function post(path: string, body?: unknown): Promise<void> {
  const init: RequestInit = { method: 'POST' };
  if (body !== undefined) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(body);
  }
  const response = await fetch(path, init);
  await ensureOk(response);
}

export function postMove(vector: Vec3): Promise<void> {
  return post('/api/ptz/move', vector);
}

export function postStop(): Promise<void> {
  return post('/api/ptz/stop');
}

export function postHome(): Promise<void> {
  return post('/api/ptz/home');
}

/** Best-effort stop that survives page unload. Never throws. */
export function postStopKeepalive(): Promise<void> {
  try {
    return fetch('/api/ptz/stop', { method: 'POST', keepalive: true })
      .then(() => undefined)
      .catch(() => undefined);
  } catch {
    return Promise.resolve();
  }
}
