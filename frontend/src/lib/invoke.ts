interface NativeWailsWindow {
  chrome?: { webview?: { postMessage?: unknown } };
  webkit?: { messageHandlers?: { external?: { postMessage?: unknown } } };
  wails?: { invoke?: unknown };
}

/** Reports whether the page is running inside a native Wails v3 WebView rather than a browser preview. */
export function isDesktop(_binding = 'App'): boolean {
  if (typeof window === 'undefined') return false;
  const win = window as unknown as NativeWailsWindow;
  return Boolean(
    win.chrome?.webview?.postMessage ||
      win.webkit?.messageHandlers?.external?.postMessage ||
      win.wails?.invoke,
  );
}

/** Invoke a typed Wails v3 service binding with an optional browser-preview fallback. */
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
