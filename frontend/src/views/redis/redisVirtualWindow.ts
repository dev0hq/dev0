export interface VirtualWindow {
  start: number;
  end: number;
  padTop: number;
  padBottom: number;
}

export const MAX_VIRTUAL_ROWS = 80;

/**
 * Computes a bounded visible slice [start, end) for fixed-height virtualized lists.
 * Always guarantees (end - start) <= maxRows (default 80) regardless of list size or viewport height.
 */
export function computeVirtualWindow(
  totalCount: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan = 8,
  maxRows = MAX_VIRTUAL_ROWS,
): VirtualWindow {
  if (totalCount <= 0 || rowHeight <= 0 || maxRows <= 0) {
    return { start: 0, end: 0, padTop: 0, padBottom: 0 };
  }
  const safeScrollTop = Math.max(0, scrollTop);
  const safeViewport = Math.max(rowHeight, viewportHeight || rowHeight * 14);
  const visibleRows = Math.ceil(safeViewport / rowHeight);
  const cappedCount = Math.max(1, Math.min(maxRows, totalCount, visibleRows + overscan * 2));

  const firstVisible = Math.floor(safeScrollTop / rowHeight);
  let start = Math.max(0, firstVisible - overscan);
  if (start + cappedCount > totalCount) {
    start = Math.max(0, totalCount - cappedCount);
  }
  const end = Math.min(totalCount, start + cappedCount);
  return {
    start,
    end,
    padTop: start * rowHeight,
    padBottom: Math.max(0, (totalCount - end) * rowHeight),
  };
}
