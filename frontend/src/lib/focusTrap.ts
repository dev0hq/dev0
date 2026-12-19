export interface FocusTrapOptions {
  active?: boolean;
  initialFocus?: string;
  onEscape?: () => void;
  restoreFocus?: boolean;
}

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled]):not([type="hidden"])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',');

function getFocusable(node: HTMLElement): HTMLElement[] {
  return Array.from(node.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter((el) => {
    return el.offsetParent !== null || el === document.activeElement;
  });
}

/**
 * Svelte action that traps keyboard Tab focus inside a dialog element, sets initial focus,
 * optionally invokes onEscape on Escape keydown, and restores focus to the trigger element on destroy.
 */
export function focusTrap(node: HTMLElement, options: FocusTrapOptions = {}) {
  let opts = { active: true, restoreFocus: true, ...options };
  let previousFocus: HTMLElement | null = null;

  function focusInitial() {
    if (!opts.active) return;
    queueMicrotask(() => {
      if (!opts.active || !node.isConnected) return;
      if (opts.initialFocus) {
        const target = node.querySelector<HTMLElement>(opts.initialFocus);
        if (target) {
          target.focus();
          return;
        }
      }
      const items = getFocusable(node);
      if (items.length > 0) {
        items[0].focus();
      } else {
        if (!node.hasAttribute('tabindex')) node.setAttribute('tabindex', '-1');
        node.focus();
      }
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (!opts.active) return;
    if (e.key === 'Escape' && opts.onEscape) {
      e.stopPropagation();
      opts.onEscape();
      return;
    }
    if (e.key !== 'Tab') return;
    const items = getFocusable(node);
    if (items.length === 0) {
      e.preventDefault();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const current = document.activeElement as HTMLElement | null;
    if (e.shiftKey) {
      if (!current || !node.contains(current) || current === first) {
        e.preventDefault();
        last.focus();
      }
    } else if (!current || !node.contains(current) || current === last) {
      e.preventDefault();
      first.focus();
    }
  }

  if (opts.active) {
    previousFocus = document.activeElement as HTMLElement | null;
    focusInitial();
  }
  node.addEventListener('keydown', handleKeydown);

  return {
    update(next: FocusTrapOptions = {}) {
      const wasActive = opts.active;
      opts = { active: true, restoreFocus: true, ...next };
      if (!wasActive && opts.active) {
        previousFocus = document.activeElement as HTMLElement | null;
        focusInitial();
      } else if (wasActive && !opts.active && opts.restoreFocus && previousFocus?.isConnected) {
        previousFocus.focus();
        previousFocus = null;
      }
    },
    destroy() {
      node.removeEventListener('keydown', handleKeydown);
      if (opts.restoreFocus && previousFocus?.isConnected) {
        const target = previousFocus;
        queueMicrotask(() => {
          if (target.isConnected) target.focus();
        });
      }
    },
  };
}
