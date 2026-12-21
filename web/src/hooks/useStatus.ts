import { useEffect, useState } from 'react';
import { fetchStatus, type Status } from '../api';

export interface StatusState {
  status: Status | null;
  online: boolean;
}

/** Polls /api/status every intervalMs without overlapping requests. */
export function useStatus(intervalMs = 1000): StatusState {
  const [status, setStatus] = useState<Status | null>(null);
  const [online, setOnline] = useState(true);

  useEffect(() => {
    let disposed = false;
    let timer: number | undefined;
    const lifetime = new AbortController();

    const tick = async () => {
      const current = new AbortController();
      const abortCurrent = () => current.abort();
      lifetime.signal.addEventListener('abort', abortCurrent);
      try {
        const next = await fetchStatus(current.signal);
        if (!disposed) {
          setStatus(next);
          setOnline(true);
        }
      } catch (error) {
        if (!disposed && !(error instanceof DOMException && error.name === 'AbortError')) {
          setStatus(null);
          setOnline(false);
        }
      } finally {
        lifetime.signal.removeEventListener('abort', abortCurrent);
        if (!disposed) {
          timer = window.setTimeout(() => {
            void tick();
          }, intervalMs);
        }
      }
    };

    void tick();
    return () => {
      disposed = true;
      lifetime.abort();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [intervalMs]);

  return { status, online };
}
