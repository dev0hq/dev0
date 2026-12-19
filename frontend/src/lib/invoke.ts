interface WailsWindow {
  go?: {
    app?: Record<string, Record<string, unknown> | undefined>;
  };
}

/** Reports whether the named Wails Go binding struct is attached to window.go.app. */
export function isDesktop(binding = 'App'): boolean {
  if (typeof window === 'undefined') return false;
  const win = window as unknown as WailsWindow;
  return Boolean(win.go?.app?.[binding]);
}

/** Invoke a typed Wails binding method with an optional browser-preview fallback. */
export function invoke<T>(
  binding: string,
  method: string,
  callDesktop: () => Promise<unknown>,
  fallback?: () => T | Promise<T>,
): Promise<T> {
  if (isDesktop(binding)) {
    return callDesktop() as Promise<T>;
  }
  if (fallback) return Promise.resolve(fallback());
  return Promise.reject(new Error(`${binding}.${method} requires desktop runtime`));
}
