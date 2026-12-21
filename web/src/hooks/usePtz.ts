import { useCallback, useEffect, useRef, useState } from 'react';
import { describeError, postHome, postMove, postStop, postStopKeepalive } from '../api';
import { combineVectors, type Vec3 } from '../lib/vectors';

const KEEPALIVE_MS = 500;
const EPS = 0.0005;

function sameVector(a: Vec3, b: Vec3): boolean {
  return (
    Math.abs(a.x - b.x) < EPS &&
    Math.abs(a.y - b.y) < EPS &&
    Math.abs(a.zoom - b.zoom) < EPS
  );
}

function isZeroVector(v: Vec3): boolean {
  return Math.abs(v.x) < EPS && Math.abs(v.y) < EPS && Math.abs(v.zoom) < EPS;
}

export interface PtzController {
  /** Starts or updates a hold; id is unique per physical button/key. */
  press(id: string, vector: Vec3): void;
  release(id: string): void;
  releaseAll(): void;
  stop(): void;
  home(): void;
  activeIds: ReadonlySet<string>;
  error: string | null;
  clearError(): void;
}

/**
 * Hold-to-move PTZ controller. It sends a move immediately, repeats it every
 * 500 ms as a backend watchdog keepalive and sends stop when all holds end.
 * Commands are serialized so stop can never overtake a still-pending move.
 */
export function usePtz(speed: number): PtzController {
  const [activeIds, setActiveIds] = useState<ReadonlySet<string>>(() => new Set());
  const [error, setError] = useState<string | null>(null);

  const activeRef = useRef<Map<string, Vec3>>(new Map());
  const speedRef = useRef(speed);
  const keepAliveRef = useRef<number | null>(null);
  const lastSentRef = useRef<Vec3 | null>(null);
  const queueRef = useRef<Promise<void>>(Promise.resolve());
  const mountedRef = useRef(true);

  const snapshotActive = useCallback(() => {
    setActiveIds(new Set(activeRef.current.keys()));
  }, []);

  const stopKeepAlive = useCallback(() => {
    if (keepAliveRef.current !== null) {
      window.clearInterval(keepAliveRef.current);
      keepAliveRef.current = null;
    }
  }, []);

  const reportError = useCallback((cause: unknown) => {
    if (mountedRef.current) setError(describeError(cause));
  }, []);

  const enqueue = useCallback((task: () => Promise<void>) => {
    const next = queueRef.current.then(task, task);
    queueRef.current = next.catch(() => undefined);
    return next;
  }, []);

  const failAndStop = useCallback(
    async (cause: unknown) => {
      activeRef.current.clear();
      if (mountedRef.current) setActiveIds(new Set());
      stopKeepAlive();
      lastSentRef.current = null;
      reportError(cause);
      try {
        await postStop();
      } catch {
        // Watchdog on the backend will stop the camera if this fails.
      }
    },
    [reportError, stopKeepAlive],
  );

  const startKeepAlive = useCallback(() => {
    if (keepAliveRef.current !== null) return;
    keepAliveRef.current = window.setInterval(() => {
      void enqueue(async () => {
        if (activeRef.current.size === 0) return;
        const vector = combineVectors(activeRef.current.values(), speedRef.current);
        if (isZeroVector(vector)) return;
        try {
          await postMove(vector);
          lastSentRef.current = vector;
        } catch (cause) {
          await failAndStop(cause);
        }
      });
    }, KEEPALIVE_MS);
  }, [enqueue, failAndStop]);

  const sync = useCallback(() => {
    snapshotActive();
    void enqueue(async () => {
      if (activeRef.current.size === 0) {
        const wasMoving = lastSentRef.current !== null || keepAliveRef.current !== null;
        stopKeepAlive();
        lastSentRef.current = null;
        if (wasMoving) {
          try {
            await postStop();
          } catch (cause) {
            reportError(cause);
          }
        }
        return;
      }

      const vector = combineVectors(activeRef.current.values(), speedRef.current);
      if (isZeroVector(vector)) {
        // Opposite holds cancel out: stop motion but keep holds active so
        // releasing one of them resumes movement.
        stopKeepAlive();
        if (lastSentRef.current !== null) {
          lastSentRef.current = null;
          try {
            await postStop();
          } catch (cause) {
            reportError(cause);
          }
        }
        return;
      }

      if (
        lastSentRef.current !== null &&
        keepAliveRef.current !== null &&
        sameVector(lastSentRef.current, vector)
      ) {
        return;
      }

      try {
        await postMove(vector);
        lastSentRef.current = vector;
        if (mountedRef.current) setError(null);
        startKeepAlive();
      } catch (cause) {
        await failAndStop(cause);
      }
    });
  }, [enqueue, failAndStop, reportError, snapshotActive, startKeepAlive, stopKeepAlive]);

  const press = useCallback(
    (id: string, vector: Vec3) => {
      if (activeRef.current.has(id)) return;
      activeRef.current.set(id, vector);
      sync();
    },
    [sync],
  );

  const release = useCallback(
    (id: string) => {
      if (!activeRef.current.delete(id)) return;
      sync();
    },
    [sync],
  );

  const releaseAll = useCallback(() => {
    if (activeRef.current.size === 0) return;
    activeRef.current.clear();
    sync();
  }, [sync]);

  const stop = useCallback(() => {
    activeRef.current.clear();
    snapshotActive();
    void enqueue(async () => {
      stopKeepAlive();
      lastSentRef.current = null;
      try {
        await postStop();
        if (mountedRef.current) setError(null);
      } catch (cause) {
        reportError(cause);
      }
    });
  }, [enqueue, reportError, snapshotActive, stopKeepAlive]);

  const home = useCallback(() => {
    activeRef.current.clear();
    snapshotActive();
    void enqueue(async () => {
      stopKeepAlive();
      lastSentRef.current = null;
      try {
        await postHome();
        if (mountedRef.current) setError(null);
      } catch (cause) {
        reportError(cause);
        try {
          await postStop();
        } catch {
          // Best-effort safety stop.
        }
      }
    });
  }, [enqueue, reportError, snapshotActive, stopKeepAlive]);

  const clearError = useCallback(() => setError(null), []);

  // Speed changes while holding are applied immediately.
  useEffect(() => {
    if (speedRef.current === speed) return;
    speedRef.current = speed;
    if (activeRef.current.size > 0) sync();
  }, [speed, sync]);

  // Release all holds when the page loses focus/hidden and stop on unload.
  useEffect(() => {
    mountedRef.current = true;

    const onBlur = () => releaseAll();
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') releaseAll();
    };
    const onPageHide = () => {
      activeRef.current.clear();
      stopKeepAlive();
      lastSentRef.current = null;
      void postStopKeepalive();
    };

    window.addEventListener('blur', onBlur);
    window.addEventListener('pagehide', onPageHide);
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      mountedRef.current = false;
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('pagehide', onPageHide);
      document.removeEventListener('visibilitychange', onVisibility);
      activeRef.current.clear();
      stopKeepAlive();
      lastSentRef.current = null;
      void postStopKeepalive();
    };
  }, [releaseAll, stopKeepAlive]);

  return { press, release, releaseAll, stop, home, activeIds, error, clearError };
}
