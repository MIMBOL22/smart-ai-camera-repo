import type { Status } from '../api';
import { formatMode } from '../lib/vectors';

interface ViewfinderProps {
  status: Status | null;
  online: boolean;
  mode: string;
  session: number;
  streamError: boolean;
  now: Date;
  onRetry: () => void;
  onStreamError: () => void;
  onStreamLoad: () => void;
}

type StateKind = 'connecting' | 'waiting' | 'error';

interface ViewState {
  kind: StateKind;
  title: string;
  detail: string;
  retry: boolean;
}

function pluralViewers(count: number): string {
  const mod10 = count % 10;
  const mod100 = count % 100;
  if (mod10 === 1 && mod100 !== 11) return `${count} зритель`;
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return `${count} зрителя`;
  return `${count} зрителей`;
}

function badgeTone(online: boolean, mode: string): string {
  if (!online || mode === 'offline') return 'bad';
  if (mode === 'rtsp') return 'ok';
  if (mode === 'snapshot') return 'warn';
  return 'muted';
}

function StateGlyph({ kind }: { kind: StateKind }) {
  if (kind === 'connecting') {
    return <span className="spinner" aria-hidden="true" />;
  }
  if (kind === 'error') {
    return (
      <svg className="viewfinder__glyph" viewBox="0 0 24 24" aria-hidden="true">
        <path d="M12 4.5v9.5" />
        <circle cx="12" cy="18.2" r="1.25" fill="currentColor" stroke="none" />
      </svg>
    );
  }
  return (
    <svg className="viewfinder__glyph" viewBox="0 0 24 24" aria-hidden="true">
      <circle cx="12" cy="12" r="8.25" />
      <path d="M12 7.6v4.7l2.9 1.9" />
    </svg>
  );
}

export function Viewfinder({
  status,
  online,
  mode,
  session,
  streamError,
  now,
  onRetry,
  onStreamError,
  onStreamLoad,
}: ViewfinderProps) {
  const video = status?.video ?? null;
  const age = typeof video?.last_frame_age_ms === 'number' ? video.last_frame_age_ms : null;
  const stale = age !== null && age > 3000;
  const host = status?.camera.host || '192.168.0.25';

  let state: ViewState | null = null;
  if (!online) {
    state = {
      kind: 'error',
      title: 'Нет связи с сервером',
      detail: 'Проверьте, что сервис запущен, и повторите попытку.',
      retry: true,
    };
  } else if (!status) {
    state = {
      kind: 'connecting',
      title: 'Подключаемся…',
      detail: 'Запрашиваем состояние камеры.',
      retry: false,
    };
  } else if (streamError) {
    state = {
      kind: 'connecting',
      title: 'Переподключаем поток…',
      detail: 'Соединение с видео прервалось, восстанавливаем.',
      retry: true,
    };
  } else if (mode === 'offline') {
    state = {
      kind: 'error',
      title: 'Нет связи с камерой',
      detail: video?.error || 'Камера не отдаёт видео.',
      retry: true,
    };
  } else if (mode === 'idle') {
    state = {
      kind: 'connecting',
      title: 'Ожидание потока',
      detail: 'Поток запустится при подключении зрителя.',
      retry: false,
    };
  } else if (mode === 'starting') {
    state = {
      kind: 'connecting',
      title: 'Подключаемся…',
      detail: 'Запускаем поток с камеры.',
      retry: false,
    };
  } else if ((mode === 'rtsp' || mode === 'snapshot') && age === null) {
    state = {
      kind: 'connecting',
      title: 'Получаем первый кадр…',
      detail: mode === 'snapshot' ? 'Камера отдаёт резервные снимки.' : 'Ожидаем поток RTSP.',
      retry: false,
    };
  } else if (stale) {
    state = {
      kind: 'waiting',
      title: 'Кадры задерживаются',
      detail: video?.error || `Последний кадр был ${Math.round((age ?? 0) / 1000)} с назад.`,
      retry: true,
    };
  }

  const tone = badgeTone(online, mode);
  const badge = online ? formatMode(mode) : 'Нет связи';
  const fps = video?.fps ?? 0;
  const viewers = video?.viewers ?? 0;
  const sourceLabel =
    mode === 'rtsp' ? 'RTSP → MJPEG' : mode === 'snapshot' ? 'Снимки → MJPEG' : '—';
  const clock = now.toLocaleTimeString('ru-RU', { hour12: false });

  return (
    <section className="viewfinder panel" aria-label="Видео с камеры">
      <header className="panel-head">
        <div className="panel-head__title">
          <span className="panel-head__index">01</span>
          <h2>Прямой эфир</h2>
        </div>
        <span className="panel-meta">Камера 01 · {host}</span>
      </header>

      <div className="viewfinder__stage">
        <div className="viewfinder__media">
          <img
            key={session}
            className="viewfinder__img"
            src={`/api/stream.mjpg?session=${session}`}
            alt="Прямой эфир с камеры"
            draggable={false}
            onError={onStreamError}
            onLoad={onStreamLoad}
          />

          <div className="viewfinder__overlay">
            <span className={`chip chip--${tone}`}>
              <i className="chip__dot" aria-hidden="true" />
              {badge}
            </span>
            <time className="viewfinder__clock" dateTime={now.toISOString()}>
              {clock}
            </time>
          </div>

          {state ? (
            <div
              className={`viewfinder__state viewfinder__state--${state.kind}`}
              role="status"
              aria-live="polite"
            >
              <div className="viewfinder__state-card">
                <StateGlyph kind={state.kind} />
                <p className="viewfinder__state-title">{state.title}</p>
                <p className="viewfinder__state-detail">{state.detail}</p>
                {state.retry ? (
                  <button type="button" className="viewfinder__retry" onClick={onRetry}>
                    Переподключить
                  </button>
                ) : null}
              </div>
            </div>
          ) : null}
        </div>
      </div>

      <dl className="viewfinder__meta">
        <div className="viewfinder__meta-item">
          <dt>Источник</dt>
          <dd>{sourceLabel}</dd>
        </div>
        <div className="viewfinder__meta-item">
          <dt>Частота</dt>
          <dd>
            <b>{fps > 0 ? fps.toFixed(1).replace('.', ',') : '—'}</b> кадр/с
          </dd>
        </div>
        <div className="viewfinder__meta-item">
          <dt>Зрители</dt>
          <dd>{pluralViewers(viewers)}</dd>
        </div>
      </dl>
    </section>
  );
}
