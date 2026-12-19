export interface ToastItem {
  id: number;
  kind: 'ok' | 'info' | 'warn' | 'err';
  message: string;
}

let clipboardFallback: ((text: string) => Promise<boolean>) | null = null;

/** Registers a native desktop clipboard writer used when navigator.clipboard is unavailable or denied. */
export function setClipboardFallback(fn: (text: string) => Promise<boolean>): void {
  clipboardFallback = fn;
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    if (clipboardFallback) {
      try {
        return await clipboardFallback(text);
      } catch {
        return false;
      }
    }
    return false;
  }
}

export function loadPref(key: string, fallback = ''): string {
  try {
    return localStorage.getItem(`dev0-pref-${key}`) ?? fallback;
  } catch {
    return fallback;
  }
}

export function savePref(key: string, value: string): void {
  try {
    localStorage.setItem(`dev0-pref-${key}`, value);
  } catch {
    // Ignore storage failures.
  }
}

function parseHexRGB(hex: string): [number, number, number] | null {
  const clean = hex.trim().replace(/^#/, '');
  if (!/^[0-9a-fA-F]{6}$/.test(clean)) return null;
  return [parseInt(clean.slice(0, 2), 16), parseInt(clean.slice(2, 4), 16), parseInt(clean.slice(4, 6), 16)];
}

export function relativeLuminance(hex: string): number {
  const rgb = parseHexRGB(hex);
  if (!rgb) return 0;
  const lin = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  };
  return 0.2126 * lin(rgb[0]) + 0.7152 * lin(rgb[1]) + 0.0722 * lin(rgb[2]);
}

export function contrastRatio(hexA: string, hexB: string): number {
  const l1 = relativeLuminance(hexA);
  const l2 = relativeLuminance(hexB);
  const hi = Math.max(l1, l2);
  const lo = Math.min(l1, l2);
  return (hi + 0.05) / (lo + 0.05);
}

/** Picks dark (#16130e) or light (#fcfbf8) ink with the higher WCAG contrast ratio. */
export function accentInkFor(hex: string): string {
  const darkInk = '#16130e';
  const lightInk = '#fcfbf8';
  return contrastRatio(hex, darkInk) >= contrastRatio(hex, lightInk) ? darkInk : lightInk;
}
