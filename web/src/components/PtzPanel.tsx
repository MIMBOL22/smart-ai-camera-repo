import type { MouseEvent as ReactMouseEvent, PointerEvent as ReactPointerEvent } from 'react';
import type { CameraStatus, PtzView } from '../api';
import type { PtzController } from '../hooks/usePtz';
import { DIRECTIONS, ZOOM_IN, ZOOM_OUT, type DirectionId, type Vec3 } from '../lib/vectors';

interface PtzPanelProps {
  ptz: PtzView | null;
  camera: CameraStatus | null;
  speed: number;
  onSpeedChange: (value: number) => void;
  controller: PtzController;
}

const GRID_POSITION: Record<DirectionId, string> = {
  NW: '1 / 1',
  N: '1 / 2',
  NE: '1 / 3',
  W: '2 / 1',
  E: '2 / 3',
  SW: '3 / 1',
  S: '3 / 2',
  SE: '3 / 3',
};

function formatCoord(value: number): string {
  const normalized = Object.is(value, -0) ? 0 : value;
  return normalized.toFixed(2);
}

function ArrowIcon({ rotation }: { rotation: number }) {
  return (
    <svg
      className="pad__arrow"
      viewBox="0 0 24 24"
      aria-hidden="true"
      style={{ transform: `rotate(${rotation}deg)` }}
    >
      <path d="M12 5.2 19 13h-4.4v6h-5.2v-6H5z" />
    </svg>
  );
}

function HomeIcon() {
  return (
    <svg className="home__icon" viewBox="0 0 24 24" aria-hidden="true">
      <path d="M4 11.2 12 4.5l8 6.7" />
      <path d="M6.3 10v9h11.4v-9" />
      <path d="M10.2 19v-5.2h3.6V19" />
    </svg>
  );
}

function holdHandlers(controller: PtzController, id: string, vector: Vec3) {
  return {
    onPointerDown: (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (event.pointerType === 'mouse' && event.button !== 0) return;
      event.preventDefault();
      try {
        event.currentTarget.setPointerCapture(event.pointerId);
      } catch {
        // Pointer capture is best-effort (synthetic events lack a pointer id).
      }
      controller.press(id, vector);
    },
    onPointerUp: (event: ReactPointerEvent<HTMLButtonElement>) => {
      controller.release(id);
      if (event.currentTarget.hasPointerCapture(event.pointerId)) {
        event.currentTarget.releasePointerCapture(event.pointerId);
      }
    },
    onPointerCancel: () => controller.release(id),
    onLostPointerCapture: () => controller.release(id),
    onContextMenu: (event: ReactMouseEvent<HTMLButtonElement>) => event.preventDefault(),
  };
}

export function PtzPanel({ ptz, camera, speed, onSpeedChange, controller }: PtzPanelProps) {
  const errorText = controller.error ?? ptz?.error ?? null;
  const anyActive = controller.activeIds.size > 0;
  const ledTone = errorText ? 'bad' : anyActive ? 'ok' : 'muted';
  const ledLabel = errorText ? 'Нет отклика' : anyActive ? 'Движение' : 'Готов';
  const speedStep = Math.round(speed * 10);

  return (
    <section className="ptz panel" aria-label="Управление камерой">
      <header className="panel-head">
        <div className="panel-head__title">
          <span className="panel-head__index">02</span>
          <h2>Поворот и зум</h2>
        </div>
        <span className={`chip chip--${ledTone}`}>
          <i className="chip__dot" aria-hidden="true" />
          {ledLabel}
        </span>
      </header>

      <div className="ptz__body">
        <div className="ptz__controls">
          <div className="pad" role="group" aria-label="Направление камеры">
            {DIRECTIONS.map((direction) => {
              const id = `pan:${direction.id}`;
              const active = controller.activeIds.has(id);
              return (
                <button
                  key={direction.id}
                  type="button"
                  className={`pad__btn pad__btn--${direction.id.toLowerCase()}${active ? ' is-active' : ''}`}
                  style={{ gridArea: GRID_POSITION[direction.id] }}
                  aria-label={direction.label}
                  title={direction.label}
                  {...holdHandlers(controller, id, { x: direction.x, y: direction.y, zoom: 0 })}
                >
                  <ArrowIcon rotation={direction.rotation} />
                </button>
              );
            })}

            <button
              type="button"
              className="pad__stop"
              aria-label="Стоп"
              title="Стоп (пробел)"
              onClick={() => controller.stop()}
            >
              <span className="pad__stop-icon" aria-hidden="true" />
              <span className="pad__stop-label" aria-hidden="true">
                стоп
              </span>
            </button>
          </div>

          <div className="ptz__side">
            <span className="control-label" id="zoom-label">
              Зум
            </span>
            <div className="zoom" role="group" aria-labelledby="zoom-label">
              <button
                type="button"
                className={`zoom__btn${controller.activeIds.has('zoom:in') ? ' is-active' : ''}`}
                aria-label="Приблизить"
                title="Приблизить (+)"
                {...holdHandlers(controller, 'zoom:in', ZOOM_IN)}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <path d="M12 5v14M5 12h14" />
                </svg>
              </button>
              <button
                type="button"
                className={`zoom__btn${controller.activeIds.has('zoom:out') ? ' is-active' : ''}`}
                aria-label="Отдалить"
                title="Отдалить (−)"
                {...holdHandlers(controller, 'zoom:out', ZOOM_OUT)}
              >
                <svg viewBox="0 0 24 24" aria-hidden="true">
                  <path d="M5 12h14" />
                </svg>
              </button>
            </div>

            <button type="button" className="home" onClick={() => controller.home()} title="Домой (H)">
              <HomeIcon />
              Домой
            </button>
          </div>
        </div>

        <div className="speed">
          <div className="speed__head">
            <label htmlFor="ptz-speed">Скорость</label>
            <output htmlFor="ptz-speed">{speedStep} / 10</output>
          </div>
          <input
            id="ptz-speed"
            className="speed__range"
            type="range"
            min={0.1}
            max={1}
            step={0.05}
            value={speed}
            onChange={(event) => onSpeedChange(Number(event.currentTarget.value))}
          />
          <div className="speed__scale" aria-hidden="true">
            <span>плавно</span>
            <span>быстро</span>
          </div>
        </div>

        <div className="ptz__telemetry">
          <span className="control-label">Позиция</span>
          {ptz?.telemetry ? (
            <dl className="coords">
              <div className="coords__cell">
                <dt>Pan</dt>
                <dd>{formatCoord(ptz.pan)}</dd>
              </div>
              <div className="coords__cell">
                <dt>Tilt</dt>
                <dd>{formatCoord(ptz.tilt)}</dd>
              </div>
              <div className="coords__cell">
                <dt>Zoom</dt>
                <dd>{formatCoord(ptz.zoom)}</dd>
              </div>
            </dl>
          ) : (
            <p className="ptz__note">Камера не передаёт координаты</p>
          )}
        </div>

        <div className="ptz__facts">
          <span className="control-label">Камера</span>
          <dl className="facts">
            <div className="facts__row">
              <dt>Модель</dt>
              <dd title={camera?.model || undefined}>{camera?.model || '—'}</dd>
            </div>
            <div className="facts__row">
              <dt>Прошивка</dt>
              <dd title={camera?.firmware || undefined}>{camera?.firmware || '—'}</dd>
            </div>
            <div className="facts__row">
              <dt>Серийный</dt>
              <dd>{camera?.serial || '—'}</dd>
            </div>
            <div className="facts__row">
              <dt>Адрес</dt>
              <dd>{camera?.host || '—'}</dd>
            </div>
          </dl>
        </div>

        {errorText ? (
          <p className="ptz__error" role="status" aria-live="polite">
            {errorText}
          </p>
        ) : null}

        <p className="ptz__hint">
          Удерживайте сектор или стрелки клавиш. <kbd>H</kbd> — домой, <kbd>Пробел</kbd> — стоп.
        </p>
      </div>
    </section>
  );
}
