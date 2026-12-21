import { useCallback, useEffect, useRef, useState } from 'react';
import { PtzPanel } from './components/PtzPanel';
import { Viewfinder } from './components/Viewfinder';
import { usePtz } from './hooks/usePtz';
import { useStatus } from './hooks/useStatus';
import {
  DEFAULT_SPEED,
  ZOOM_IN,
  ZOOM_OUT,
  clampSpeed,
  formatMode,
  type Vec3,
} from './lib/vectors';

const KEY_VECTORS: Record<string, Vec3> = {
  ArrowUp: { x: 0, y: 1, zoom: 0 },
  ArrowDown: { x: 0, y: -1, zoom: 0 },
  ArrowLeft: { x: -1, y: 0, zoom: 0 },
  ArrowRight: { x: 1, y: 0, zoom: 0 },
  Equal: ZOOM_IN,
  NumpadAdd: ZOOM_IN,
  Minus: ZOOM_OUT,
  NumpadSubtract: ZOOM_OUT,
};

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  return ['INPUT', 'TEXTAREA', 'SELECT'].includes(target.tagName);
}

function isButtonTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.closest('button, a, [role="button"]') !== null;
}

function ApertureMark() {
  const points = Array.from({ length: 6 }, (_, index) => {
    const angle = (Math.PI * 2 * index) / 6 - Math.PI / 2;
    return [20 + 13 * Math.cos(angle), 20 + 13 * Math.sin(angle)] as const;
  });
  const blades = points
    .map((point, index) => {
      const next = points[(index + 2) % 6];
      return `M${point[0].toFixed(1)} ${point[1].toFixed(1)} L${next[0].toFixed(1)} ${next[1].toFixed(1)}`;
    })
    .join(' ');

  return (
    <svg className="brand__mark" viewBox="0 0 40 40" aria-hidden="true">
      <circle cx="20" cy="20" r="18.25" fill="none" stroke="currentColor" strokeOpacity="0.32" strokeWidth="1.4" />
      <path d={blades} fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" />
      <circle cx="20" cy="20" r="3.1" fill="currentColor" />
    </svg>
  );
}

export default function App() {
  const { status, online } = useStatus(1000);
  const [speed, setSpeed] = useState(DEFAULT_SPEED);
  const ptz = usePtz(speed);

  const [session, setSession] = useState(0);
  const [streamError, setStreamError] = useState(false);
  const retryTimerRef = useRef<number | null>(null);
  const lastRetryAtRef = useRef(0);
  const backoffRef = useRef(1000);

  const [now, setNow] = useState(() => new Date());

  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  useEffect(
    () => () => {
      if (retryTimerRef.current !== null) {
        window.clearTimeout(retryTimerRef.current);
        retryTimerRef.current = null;
      }
    },
    [],
  );

  const scheduleReconnect = useCallback((delay: number) => {
    if (retryTimerRef.current !== null) return;
    retryTimerRef.current = window.setTimeout(() => {
      retryTimerRef.current = null;
      lastRetryAtRef.current = Date.now();
      setSession((value) => value + 1);
    }, delay);
  }, []);

  const handleRetry = useCallback(() => {
    if (retryTimerRef.current !== null) {
      window.clearTimeout(retryTimerRef.current);
      retryTimerRef.current = null;
    }
    lastRetryAtRef.current = Date.now();
    backoffRef.current = 1000;
    setStreamError(false);
    setSession((value) => value + 1);
  }, []);

  const handleStreamError = useCallback(() => {
    setStreamError(true);
    const delay = backoffRef.current;
    backoffRef.current = backoffRef.current === 1000 ? 2000 : 3000;
    scheduleReconnect(delay);
  }, [scheduleReconnect]);

  const handleStreamLoad = useCallback(() => {
    backoffRef.current = 1000;
    setStreamError(false);
  }, []);

  const video = status?.video ?? null;
  useEffect(() => {
    if (!online || !video) return;
    if (video.viewers <= 0) return;
    if (video.mode !== 'rtsp' && video.mode !== 'snapshot') return;
    if (typeof video.last_frame_age_ms !== 'number') return;
    if (video.last_frame_age_ms <= 3000) return;
    const current = Date.now();
    if (current - lastRetryAtRef.current > 3000) {
      lastRetryAtRef.current = current;
      setSession((value) => value + 1);
    }
  }, [online, video]);

  const { press, release, stop: ptzStop, home: ptzHome } = ptz;
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.ctrlKey || event.metaKey || event.altKey) return;
      if (isEditableTarget(event.target)) return;

      if (event.code === 'Space') {
        if (isButtonTarget(event.target)) return;
        event.preventDefault();
        if (!event.repeat) ptzStop();
        return;
      }

      const key = event.key.toLowerCase();
      if (event.code === 'KeyH' || event.code === 'Home' || key === 'h' || key === 'р') {
        event.preventDefault();
        if (!event.repeat) ptzHome();
        return;
      }

      const vector = KEY_VECTORS[event.code];
      if (!vector) return;
      event.preventDefault();
      if (event.repeat) return;
      press(`key:${event.code}`, vector);
    };

    const onKeyUp = (event: KeyboardEvent) => {
      if (!KEY_VECTORS[event.code]) return;
      release(`key:${event.code}`);
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
    };
  }, [press, release, ptzStop, ptzHome]);

  const camera = status?.camera ?? null;
  const host = camera?.host || '192.168.0.25';
  const mode = video?.mode ?? 'idle';
  const streamText = status ? formatMode(mode) : '—';
  const streamTone = !status
    ? 'muted'
    : mode === 'rtsp'
      ? 'ok'
      : mode === 'snapshot'
        ? 'warn'
        : mode === 'offline'
          ? 'bad'
          : 'muted';

  return (
    <div className="app">
      <header className="topbar">
        <div className="brand">
          <ApertureMark />
          <div className="brand__text">
            <span className="brand__title">Смотровая</span>
            <p className="brand__subtitle">
              Камера 01 <span className="brand__sep">/</span> <span className="mono">{host}</span>
            </p>
          </div>
        </div>

        <div className="topbar__readouts">
          <div className="readout">
            <span className="readout__label">Сервер</span>
            <span className={`chip chip--${online ? 'ok' : 'bad'}`} role="status" aria-live="polite">
              <i className="chip__dot" aria-hidden="true" />
              {online ? 'на связи' : 'нет ответа'}
            </span>
          </div>
          <div className="readout readout--stream">
            <span className="readout__label">Поток</span>
            <span className={`chip chip--${streamTone}`}>
              <i className="chip__dot" aria-hidden="true" />
              {streamText}
            </span>
          </div>
        </div>
      </header>

      <main className="workspace">
        <header className="page-head">
          <div>
            <p className="eyebrow">Смотровая · локальный просмотр</p>
            <h1>Камера 01</h1>
            <p className="lede">
              Живой поток и управление поворотом. Основной источник — RTSP, резервный — снимки
              камеры.
            </p>
          </div>
        </header>

        <Viewfinder
          status={status}
          online={online}
          mode={mode}
          session={session}
          streamError={streamError}
          now={now}
          onRetry={handleRetry}
          onStreamError={handleStreamError}
          onStreamLoad={handleStreamLoad}
        />
        <PtzPanel
          ptz={status?.ptz ?? null}
          camera={camera}
          speed={speed}
          onSpeedChange={(value) => setSpeed(clampSpeed(value))}
          controller={ptz}
        />
      </main>

      <footer className="app-footer">
        <span>Локальный просмотр · камера {host}</span>
        <span>Без авторизации — только для доверенной сети</span>
      </footer>
    </div>
  );
}
