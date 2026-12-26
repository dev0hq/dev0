<script lang="ts">
  import ConfirmModal from '../../components/ConfirmModal.svelte';
  import type { EditorInfo, PHPVersion, Site } from '../../lib/types';
  import { sitesApi } from '../../modules/sites/api';
  import QuickAppModal from './QuickAppModal.svelte';
  import RegisterSiteModal from './RegisterSiteModal.svelte';
  import SiteWorktreeDialog from './SiteWorktreeDialog.svelte';
  import TunnelAuthModal, { type TunnelStartPayload } from './TunnelAuthModal.svelte';
  import type { PendingDiscardState } from './sitesState.svelte';

  interface Props {
    regOpen: boolean;
    quickOpen: boolean;
    worktreeDialogOpen: boolean;
    tunnelAuthOpen: boolean;
    selected: Site | null;
    tld: string;
    wwwRoot: string;
    qaName: string;
    qaTemplate: string;
    qaPHP: string;
    qaEditor: string;
    qaTLS: boolean;
    qaCreateDB: boolean;
    qaDBEngine: string;
    qaBusy: boolean;
    phpVersions: PHPVersion[];
    foundEditors: EditorInfo[];
    gitBranches: string[];
    shareProviders: string[];
    shareProvider: string;
    confirmMigrateSite: Site | null;
    pendingDiscard: PendingDiscardState | null;
    onCloseReg: () => void;
    onCloseQuick: () => void;
    onSubmitQuick: () => void;
    onQaNameChange: (v: string) => void;
    onQaTemplateChange: (v: string) => void;
    onQaPHPChange: (v: string) => void;
    onQaEditorChange: (v: string) => void;
    onQaTLSChange: (v: boolean) => void;
    onQaCreateDBChange: (v: boolean) => void;
    onQaDBEngineChange: (v: string) => void;
    onCloseWorktree: () => void;
    onWorktreeProvisioned: () => void;
    onCloseTunnelAuth: () => void;
    onStartTunnel?: (payload: TunnelStartPayload) => Promise<void>;
    onCancelMigrate: () => void;
    onConfirmMigrate: (site: Site) => void;
    onCancelDiscard: () => void;
    onConfirmDiscard: (discard: PendingDiscardState) => void;
    onRefresh: () => void;
    onLog: (source: string, level: string, message: string) => void;
  }

  let {
    regOpen,
    quickOpen,
    worktreeDialogOpen,
    tunnelAuthOpen,
    selected,
    tld,
    wwwRoot,
    qaName,
    qaTemplate,
    qaPHP,
    qaEditor,
    qaTLS,
    qaCreateDB,
    qaDBEngine,
    qaBusy,
    phpVersions,
    foundEditors,
    gitBranches,
    shareProviders,
    shareProvider,
    confirmMigrateSite,
    pendingDiscard,
    onCloseReg,
    onCloseQuick,
    onSubmitQuick,
    onQaNameChange,
    onQaTemplateChange,
    onQaPHPChange,
    onQaEditorChange,
    onQaTLSChange,
    onQaCreateDBChange,
    onQaDBEngineChange,
    onCloseWorktree,
    onWorktreeProvisioned,
    onCloseTunnelAuth,
    onStartTunnel,
    onCancelMigrate,
    onConfirmMigrate,
    onCancelDiscard,
    onConfirmDiscard,
    onRefresh,
    onLog,
  }: Props = $props();
</script>

<RegisterSiteModal open={regOpen} {tld} {wwwRoot} onClose={onCloseReg} {onRefresh} {onLog} />

<QuickAppModal
  open={quickOpen}
  {qaName}
  {qaTemplate}
  {qaPHP}
  {qaEditor}
  {qaTLS}
  {qaCreateDB}
  {qaDBEngine}
  {qaBusy}
  {tld}
  {wwwRoot}
  {phpVersions}
  {foundEditors}
  onClose={onCloseQuick}
  onSubmit={onSubmitQuick}
  onNameChange={onQaNameChange}
  onTemplateChange={onQaTemplateChange}
  onPHPChange={onQaPHPChange}
  onEditorChange={onQaEditorChange}
  onTLSChange={onQaTLSChange}
  onCreateDBChange={onQaCreateDBChange}
  onDBEngineChange={onQaDBEngineChange}
/>

<SiteWorktreeDialog
  open={worktreeDialogOpen}
  site={selected}
  {gitBranches}
  onClose={onCloseWorktree}
  onProvisioned={onWorktreeProvisioned}
  {onLog}
/>

<TunnelAuthModal
  open={tunnelAuthOpen}
  providers={shareProviders}
  initialProvider={shareProvider}
  siteDomain={selected?.domain ?? ''}
  onClose={onCloseTunnelAuth}
  onHasToken={(provider) => sitesApi.hasTunnelToken(provider)}
  onSaveToken={(provider, token) => sitesApi.setTunnelToken(provider, token)}
  onDeleteToken={(provider) => sitesApi.deleteTunnelToken(provider)}
  {onStartTunnel}
  {onLog}
/>

<ConfirmModal
  open={confirmMigrateSite !== null}
  title="Run database migrations?"
  message={`Run "php artisan migrate" in "${confirmMigrateSite?.domain ?? ''}"?`}
  detail={confirmMigrateSite?.path ?? ''}
  confirmLabel="Run migrate"
  danger={true}
  onCancel={onCancelMigrate}
  onConfirm={() => {
    const tgt = confirmMigrateSite;
    if (tgt) onConfirmMigrate(tgt);
  }}
/>

<ConfirmModal
  open={pendingDiscard !== null}
  title={pendingDiscard?.title ?? 'Discard unsaved changes?'}
  message={pendingDiscard?.message ?? ''}
  confirmLabel={pendingDiscard?.confirmLabel ?? 'Discard'}
  danger={true}
  onCancel={onCancelDiscard}
  onConfirm={() => {
    if (pendingDiscard) onConfirmDiscard(pendingDiscard);
  }}
/>
