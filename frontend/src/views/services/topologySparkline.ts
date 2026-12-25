import type { TopologySparklineSample } from '../../lib/types';

export interface SparklinePoint {
  x: number;
  y: number;
  latencyMs: number;
  errors: number;
  ts: string;
}

export interface SparklineSummary {
  points: string;
  errorDots: SparklinePoint[];
  width: number;
  height: number;
  sampleCount: number;
  peakLatencyMs: number;
  avgLatencyMs: number;
  latestLatencyMs: number;
  totalErrors: number;
  hasErrors: boolean;
}

export interface SparklineOptions {
  width?: number;
  height?: number;
  pad?: number;
}

function clampNonNegFinite(n: number): number {
  return Number.isFinite(n) && n > 0 ? n : 0;
}

function roundCoord(n: number): number {
  return Math.round(n * 10) / 10;
}

export function buildSparklineSummary(
  samples: readonly TopologySparklineSample[] | null | undefined,
  opts: SparklineOptions = {},
): SparklineSummary {
  const width = opts.width && opts.width > 0 ? opts.width : 84;
  const height = opts.height && opts.height > 0 ? opts.height : 20;
  const pad = opts.pad !== undefined && opts.pad >= 0 ? opts.pad : 2;
  const innerW = Math.max(1, width - pad * 2);
  const innerH = Math.max(1, height - pad * 2);

  if (!samples || samples.length === 0) {
    return {
      points: '',
      errorDots: [],
      width,
      height,
      sampleCount: 0,
      peakLatencyMs: 0,
      avgLatencyMs: 0,
      latestLatencyMs: 0,
      totalErrors: 0,
      hasErrors: false,
    };
  }

  let peakLatencyMs = 0;
  let sumLatencyMs = 0;
  let totalErrors = 0;

  const clean = samples.map((s) => {
    const latencyMs = clampNonNegFinite(s.latencyMs);
    const errors = Math.floor(clampNonNegFinite(s.errors));
    if (latencyMs > peakLatencyMs) peakLatencyMs = latencyMs;
    sumLatencyMs += latencyMs;
    totalErrors += errors;
    return { ts: s.ts ?? '', latencyMs, errors };
  });

  const avgLatencyMs = Math.round(sumLatencyMs / clean.length);
  const latestLatencyMs = clean[clean.length - 1].latencyMs;
  const midY = roundCoord(pad + innerH / 2);
  const bottomY = roundCoord(pad + innerH);

  const mapped: SparklinePoint[] = [];
  const errorDots: SparklinePoint[] = [];

  if (clean.length === 1) {
    const s = clean[0];
    const y = peakLatencyMs === 0 ? bottomY : midY;
    const p1: SparklinePoint = { x: roundCoord(pad), y, latencyMs: s.latencyMs, errors: s.errors, ts: s.ts };
    const p2: SparklinePoint = { x: roundCoord(pad + innerW), y, latencyMs: s.latencyMs, errors: s.errors, ts: s.ts };
    mapped.push(p1, p2);
    if (s.errors > 0) {
      errorDots.push({ x: roundCoord(pad + innerW / 2), y, latencyMs: s.latencyMs, errors: s.errors, ts: s.ts });
    }
  } else {
    const denom = clean.length - 1;
    for (let i = 0; i < clean.length; i++) {
      const s = clean[i];
      const x = roundCoord(pad + (i / denom) * innerW);
      const y = peakLatencyMs === 0 ? bottomY : roundCoord(pad + innerH - (s.latencyMs / peakLatencyMs) * innerH);
      const pt: SparklinePoint = { x, y, latencyMs: s.latencyMs, errors: s.errors, ts: s.ts };
      mapped.push(pt);
      if (s.errors > 0) errorDots.push(pt);
    }
  }

  return {
    points: mapped.map((p) => `${p.x},${p.y}`).join(' '),
    errorDots,
    width,
    height,
    sampleCount: clean.length,
    peakLatencyMs,
    avgLatencyMs,
    latestLatencyMs,
    totalErrors,
    hasErrors: totalErrors > 0,
  };
}

export function formatSparklineTitle(summary: SparklineSummary, windowSec = 60): string {
  if (summary.sampleCount === 0) return `No samples in last ${windowSec}s`;
  const base = `${windowSec}s: avg ${summary.avgLatencyMs}ms · peak ${summary.peakLatencyMs}ms · last ${summary.latestLatencyMs}ms`;
  return summary.totalErrors > 0 ? `${base} · ${summary.totalErrors} err` : base;
}
