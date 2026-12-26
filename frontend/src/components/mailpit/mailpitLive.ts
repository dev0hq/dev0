import { Events } from '@wailsio/runtime';
import { servicesApi } from '../../modules/services/api';

/**
 * Starts Mailpit live refresh (backend WS -> SSE -> 4s poll fallback) and subscribes
 * to "mailpit:live-event", with a browser-side polling fallback if events are unavailable.
 */
export function startMailpitLiveRefresh(onChange: () => void): () => void {
  let active = true;
  let lastEventAt = 0;

  const off = Events.On('mailpit:live-event', () => {
    if (!active) return;
    lastEventAt = Date.now();
    onChange();
  });

  void servicesApi.mailpitStartLiveRefresh().catch(() => {
    // Polling fallback below keeps the inbox fresh when live WS/SSE cannot start.
  });

  const fallbackTimer = setInterval(() => {
    if (!active || document.visibilityState !== 'visible') return;
    if (Date.now() - lastEventAt > 6000) {
      onChange();
    }
  }, 5000);

  return () => {
    active = false;
    clearInterval(fallbackTimer);
    try {
      off?.();
    } catch {
      // Ignore teardown errors.
    }
    void servicesApi.mailpitStopLiveRefresh().catch(() => undefined);
  };
}
