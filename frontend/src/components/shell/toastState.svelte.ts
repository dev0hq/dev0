import type { ToastItem } from '../../lib/ui';

export function createToastState() {
  let items = $state<ToastItem[]>([]);
  let seq = 0;
  const timers = new Map<number, ReturnType<typeof setTimeout>>();

  function clearTimer(id: number) {
    const timer = timers.get(id);
    if (timer !== undefined) {
      clearTimeout(timer);
      timers.delete(id);
    }
  }

  function scheduleDismiss(id: number, durationMs: number) {
    clearTimer(id);
    const timer = setTimeout(() => {
      timers.delete(id);
      items = items.filter((t) => t.id !== id);
    }, durationMs);
    timers.set(id, timer);
  }

  function show(kind: ToastItem['kind'], message: string) {
    const id = ++seq;
    const next = [...items, { id, kind, message }];
    if (next.length > 4) {
      for (const evicted of next.slice(0, next.length - 4)) {
        clearTimer(evicted.id);
      }
      items = next.slice(-4);
    } else {
      items = next;
    }
    const ms = kind === 'err' ? 10000 : kind === 'warn' ? 5600 : 3200;
    scheduleDismiss(id, ms);
  }

  function pause(id: number) {
    clearTimer(id);
  }

  function resume(id: number) {
    const item = items.find((t) => t.id === id);
    if (item) scheduleDismiss(id, item.kind === 'err' ? 6000 : 2400);
  }

  function dismiss(id: number) {
    clearTimer(id);
    items = items.filter((t) => t.id !== id);
  }

  function dispose() {
    for (const timer of timers.values()) clearTimeout(timer);
    timers.clear();
  }

  return {
    get items() {
      return items;
    },
    show,
    pause,
    resume,
    dismiss,
    dispose,
  };
}
