import type { UiMenuItem } from '../../components/ui';
import type { Site } from '../../lib/types';
import type { HttpClientProtocol } from './httpHelpers';

export function buildHttpClientMenuItems(opts: {
  protocol: HttpClientProtocol;
  saveBarOpen: boolean;
  sessionVarCount: number;
  sites: Site[];
  onToggleSaveBar: () => void;
  onCopyCurl: () => void;
  onOpenPasteCurl: () => void;
  onOpenImport: () => void;
  onOpenEnvs: () => void;
  onOpenVars: () => void;
  onApplySiteOrigin: (origin: string) => void;
}): UiMenuItem[] {
  const items: UiMenuItem[] = [];
  if (opts.protocol === 'rest') {
    items.push(
      {
        id: 'save-req',
        label: opts.saveBarOpen ? 'Hide save bar' : 'Save request…',
        icon: 'save',
        onSelect: opts.onToggleSaveBar,
      },
      { id: 'copy-curl', label: 'Copy cURL', icon: 'copy', onSelect: opts.onCopyCurl },
      { id: 'paste-curl', label: 'Paste cURL…', icon: 'upload', onSelect: opts.onOpenPasteCurl },
    );
  }
  items.push(
    { id: 'import-spec', label: 'Import OpenAPI / Postman…', icon: 'upload', onSelect: opts.onOpenImport },
    { kind: 'separator', id: 'sep-env' },
    { id: 'manage-envs', label: 'Manage environments…', icon: 'sliders', onSelect: opts.onOpenEnvs },
    {
      id: 'session-vars',
      label: `Session variables${opts.sessionVarCount > 0 ? ` (${opts.sessionVarCount})` : ''}…`,
      icon: 'key',
      onSelect: opts.onOpenVars,
    },
  );
  if (opts.sites.length > 0 && opts.protocol === 'rest') {
    items.push({ kind: 'separator', id: 'sep-sites' });
    for (const s of opts.sites.slice(0, 8)) {
      const origin = `${s.tlsEnabled ? 'https' : 'http'}://${s.domain}`;
      items.push({
        id: `site-${s.domain}`,
        label: `Use ${s.domain}`,
        icon: 'globe',
        onSelect: () => opts.onApplySiteOrigin(origin),
      });
    }
  }
  return items;
}
