/** Matches backend db.IsProdEnv (prod, production, live, prod-*, prod_*, production-*, production_*, live-*, live_*). */
export function isProdEnv(env?: string | null): boolean {
  const norm = (env ?? '').trim().toLowerCase();
  if (!norm) return false;
  return (
    norm === 'prod' ||
    norm === 'production' ||
    norm === 'live' ||
    norm.startsWith('prod-') ||
    norm.startsWith('prod_') ||
    norm.startsWith('production-') ||
    norm.startsWith('production_') ||
    norm.startsWith('live-') ||
    norm.startsWith('live_')
  );
}
