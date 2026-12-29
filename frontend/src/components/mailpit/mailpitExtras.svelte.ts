import {
  servicesApi,
  type MailpitHTMLAuditReport,
  type MailpitLoopbackLinkCheck,
  type MailpitMessageDiagnostics,
  type SMTPFallbackStatus,
} from '../../modules/services/api';
import {
  EMPTY_SMTP_FALLBACK,
  loadMailpitAuditDialog,
  toggleSMTPFallbackEngine,
  type MailpitAuditDialogComponent,
} from './mailpitModalHelpers';

export interface MailpitExtrasOptions {
  isOpen: () => boolean;
  getSelectedId: () => string | null;
  getMsgSeq: () => number;
  onLog: (source: string, level: string, message: string) => void;
  onError: (msg: string) => void;
  onRefreshAfterToggle: () => Promise<void>;
}

/** Reactive state and actions for SMTP fallback toggle, offline diagnostics, and loopback link checks. */
export function createMailpitExtras(opts: MailpitExtrasOptions) {
  let fallbackStatus = $state<SMTPFallbackStatus>(EMPTY_SMTP_FALLBACK);
  let fallbackBusy = $state(false);
  let diagnostics = $state<MailpitMessageDiagnostics | null>(null);
  let linkChecks = $state<MailpitLoopbackLinkCheck[] | null>(null);
  let diagBusy = $state(false);
  let linksBusy = $state(false);
  let auditOpen = $state(false);
  let auditLoading = $state(false);
  let auditError = $state('');
  let auditReport = $state<MailpitHTMLAuditReport | null>(null);
  let AuditDialogComp = $state.raw<MailpitAuditDialogComponent | null>(null);

  async function openAudit(hasHtml: boolean) {
    const id = opts.getSelectedId();
    if (!id || !hasHtml) return;
    if (!AuditDialogComp) AuditDialogComp = await loadMailpitAuditDialog();
    auditOpen = true;
    auditLoading = true;
    auditError = '';
    auditReport = null;
    try {
      auditReport = await servicesApi.mailpitAuditMessageHTML(id);
    } catch (err) {
      auditError = String(err);
    } finally {
      auditLoading = false;
    }
  }

  function resetMessage() {
    diagnostics = null;
    linkChecks = null;
  }

  async function toggleFallback() {
    fallbackBusy = true;
    opts.onError('');
    try {
      const next = await toggleSMTPFallbackEngine(fallbackStatus.running, 1025);
      fallbackStatus = next;
      opts.onLog(
        'mailpit',
        next.running ? 'ok' : 'info',
        next.running ? `SMTP fallback listening on ${next.addr}` : 'Stopped SMTP fallback',
      );
      await opts.onRefreshAfterToggle();
    } catch (err) {
      opts.onError(String(err));
      opts.onLog('mailpit', 'err', String(err));
    } finally {
      fallbackBusy = false;
    }
  }

  async function runCheck(kind: 'diag' | 'links') {
    const id = opts.getSelectedId();
    if (!id) return;
    const seq = opts.getMsgSeq();
    if (kind === 'diag') diagBusy = true;
    else linksBusy = true;
    try {
      if (kind === 'diag') {
        const res = await servicesApi.mailpitDiagnoseMessage(id);
        if (seq === opts.getMsgSeq() && opts.isOpen()) diagnostics = res;
      } else {
        const res = await servicesApi.mailpitCheckLoopbackLinks(id);
        if (seq === opts.getMsgSeq() && opts.isOpen()) linkChecks = res;
      }
    } catch (err) {
      if (seq === opts.getMsgSeq() && opts.isOpen()) opts.onLog('mailpit', 'err', String(err));
    } finally {
      if (seq === opts.getMsgSeq()) {
        if (kind === 'diag') diagBusy = false;
        else linksBusy = false;
      }
    }
  }

  return {
    get fallbackStatus() {
      return fallbackStatus;
    },
    set fallbackStatus(v: SMTPFallbackStatus) {
      fallbackStatus = v;
    },
    get fallbackBusy() {
      return fallbackBusy;
    },
    get diagnostics() {
      return diagnostics;
    },
    get linkChecks() {
      return linkChecks;
    },
    get diagBusy() {
      return diagBusy;
    },
    get linksBusy() {
      return linksBusy;
    },
    get auditOpen() {
      return auditOpen;
    },
    set auditOpen(v: boolean) {
      auditOpen = v;
    },
    get auditLoading() {
      return auditLoading;
    },
    get auditError() {
      return auditError;
    },
    get auditReport() {
      return auditReport;
    },
    get AuditDialogComp() {
      return AuditDialogComp;
    },
    openAudit,
    resetMessage,
    toggleFallback,
    runCheck,
  };
}
