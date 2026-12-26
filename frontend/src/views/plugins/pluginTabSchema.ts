import type { PanelAction, PanelCard, PanelTable, PluginPanelSchema } from '../../modules/plugins/api';

function isSafeString(v: unknown): v is string {
  return typeof v === 'string';
}

export function validatePluginPanelSchema(raw: unknown): PluginPanelSchema | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  if (!isSafeString(obj.title) || !obj.title.trim()) return null;

  const cards: PanelCard[] = [];
  if (Array.isArray(obj.cards)) {
    for (const c of obj.cards) {
      if (!c || typeof c !== 'object') continue;
      const card = c as Record<string, unknown>;
      if (!isSafeString(card.id) || !isSafeString(card.label) || !isSafeString(card.value)) continue;
      const tone = isSafeString(card.tone) && ['ok', 'warn', 'err', 'muted'].includes(card.tone) ? card.tone : '';
      cards.push({
        id: card.id,
        label: card.label,
        value: card.value,
        tone: tone as PanelCard['tone'],
        hint: isSafeString(card.hint) ? card.hint : undefined,
      });
    }
  }

  const tables: PanelTable[] = [];
  if (Array.isArray(obj.tables)) {
    for (const t of obj.tables) {
      if (!t || typeof t !== 'object') continue;
      const tbl = t as Record<string, unknown>;
      if (!isSafeString(tbl.id) || !Array.isArray(tbl.columns) || !Array.isArray(tbl.rows)) continue;
      const columns = tbl.columns.filter(isSafeString);
      const rows = tbl.rows
        .filter(Array.isArray)
        .map((r) => (r as unknown[]).map((cell) => (isSafeString(cell) ? cell : String(cell ?? ''))));
      tables.push({
        id: tbl.id,
        title: isSafeString(tbl.title) ? tbl.title : undefined,
        columns,
        rows,
      });
    }
  }

  const actions: PanelAction[] = [];
  if (Array.isArray(obj.actions)) {
    for (const a of obj.actions) {
      if (!a || typeof a !== 'object') continue;
      const act = a as Record<string, unknown>;
      if (!isSafeString(act.id) || !isSafeString(act.label) || !isSafeString(act.method)) continue;
      const tone = isSafeString(act.tone) && ['primary', 'danger'].includes(act.tone) ? act.tone : '';
      actions.push({
        id: act.id,
        label: act.label,
        method: act.method,
        tone: tone as PanelAction['tone'],
      });
    }
  }

  return {
    title: obj.title,
    cards,
    tables,
    actions,
  };
}

export function panelToneClass(tone?: string): string {
  if (tone === 'ok' || tone === 'warn' || tone === 'err' || tone === 'muted') return tone;
  return '';
}

export function panelButtonVariant(tone?: string): 'primary' | 'danger' | 'default' {
  if (tone === 'primary' || tone === 'danger') return tone;
  return 'default';
}
