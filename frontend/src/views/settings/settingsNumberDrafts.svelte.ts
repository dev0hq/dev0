import type { Config } from '../../lib/types';
import {
  DEFAULT_DAEMON_CONFIG,
  DEFAULT_PROXY_CONFIG,
  DEFAULT_REMOTES_CONFIG,
  validateAccent,
  validateBindAddress,
  validateDaemonIdleTimeout,
  validateDnsPort,
  validateFontSize,
  validateProxyPort,
  validateRemotesTimeout,
  validateRetention,
  validateTld,
} from './settingsHelpers';

export function parseBoundedInt(val: string, apply: (n: number) => void, valid: (n: number) => boolean) {
  if (!/^\d+$/.test(val.trim())) return;
  const n = Number(val.trim());
  if (valid(n)) apply(n);
}

export function createSettingsNumberDrafts(initial: Config) {
  let fontSize = $state(String(initial.fontSize ?? 14));
  let retention = $state(String(initial.backupRetention ?? 10));
  let dnsPort = $state(String(initial.dnsPort ?? 5353));
  let proxyHttpPort = $state(String(initial.proxy?.httpPort ?? DEFAULT_PROXY_CONFIG.httpPort));
  let proxyHttpsPort = $state(String(initial.proxy?.httpsPort ?? DEFAULT_PROXY_CONFIG.httpsPort));
  let remotesTimeout = $state(String(initial.remotes?.defaultTimeoutSec ?? DEFAULT_REMOTES_CONFIG.defaultTimeoutSec));
  let daemonIdle = $state(String(initial.daemon?.idleTimeoutSec ?? 300));

  function sync(c: Config) {
    fontSize = String(c.fontSize ?? 14);
    retention = String(c.backupRetention ?? 10);
    dnsPort = String(c.dnsPort ?? 5353);
    proxyHttpPort = String(c.proxy?.httpPort ?? DEFAULT_PROXY_CONFIG.httpPort);
    proxyHttpsPort = String(c.proxy?.httpsPort ?? DEFAULT_PROXY_CONFIG.httpsPort);
    remotesTimeout = String(c.remotes?.defaultTimeoutSec ?? DEFAULT_REMOTES_CONFIG.defaultTimeoutSec);
    daemonIdle = String(c.daemon?.idleTimeoutSec ?? 300);
  }

  function validateAll(draft: Config) {
    const accentError = validateAccent(draft.accentOverride ?? '');
    const fontSizeError = validateFontSize(fontSize);
    const retentionError = validateRetention(retention);
    const tldError = validateTld(draft.tld ?? '');
    const bindError = validateBindAddress(draft.bindAddress ?? '');
    const dnsPortError = validateDnsPort(dnsPort);
    const proxyHttpPortError = validateProxyPort(proxyHttpPort, 'Proxy HTTP port');
    const proxyHttpsPortError = validateProxyPort(proxyHttpsPort, 'Proxy HTTPS port');
    const remotesTimeoutError = validateRemotesTimeout(remotesTimeout);
    const daemonIdleError = validateDaemonIdleTimeout(daemonIdle);
    const hardError =
      accentError ||
      fontSizeError ||
      tldError ||
      bindError ||
      retentionError ||
      dnsPortError ||
      proxyHttpPortError ||
      proxyHttpsPortError ||
      remotesTimeoutError ||
      daemonIdleError;
    return {
      accentError,
      fontSizeError,
      retentionError,
      tldError,
      bindError,
      dnsPortError,
      proxyHttpPortError,
      proxyHttpsPortError,
      remotesTimeoutError,
      daemonIdleError,
      hardError,
    };
  }

  return {
    get fontSize() {
      return fontSize;
    },
    set fontSize(v: string) {
      fontSize = v;
    },
    get retention() {
      return retention;
    },
    set retention(v: string) {
      retention = v;
    },
    get dnsPort() {
      return dnsPort;
    },
    set dnsPort(v: string) {
      dnsPort = v;
    },
    get proxyHttpPort() {
      return proxyHttpPort;
    },
    set proxyHttpPort(v: string) {
      proxyHttpPort = v;
    },
    get proxyHttpsPort() {
      return proxyHttpsPort;
    },
    set proxyHttpsPort(v: string) {
      proxyHttpsPort = v;
    },
    get remotesTimeout() {
      return remotesTimeout;
    },
    set remotesTimeout(v: string) {
      remotesTimeout = v;
    },
    get daemonIdle() {
      return daemonIdle;
    },
    set daemonIdle(v: string) {
      daemonIdle = v;
    },
    sync,
    validateAll,
    handlers(getDraft: () => Config, onAppearanceChange: () => void) {
      return {
        onDaemonIdleInput(val: string) {
          daemonIdle = val;
          parseBoundedInt(
            val,
            (n) => {
              const d = getDraft();
              d.daemon = { ...DEFAULT_DAEMON_CONFIG, ...(d.daemon ?? {}), idleTimeoutSec: n };
            },
            (n) => n >= 0 && n <= 86400,
          );
        },
        onFontSizeInput(val: string) {
          fontSize = val;
          parseBoundedInt(
            val,
            (n) => {
              getDraft().fontSize = n;
              onAppearanceChange();
            },
            (n) => n >= 12 && n <= 18,
          );
        },
        onDnsPortInput(val: string) {
          dnsPort = val;
          parseBoundedInt(
            val,
            (n) => (getDraft().dnsPort = n),
            (n) => n === 53 || (n >= 1024 && n <= 65535),
          );
        },
        onProxyHttpPortInput(val: string) {
          proxyHttpPort = val;
          parseBoundedInt(
            val,
            (n) => {
              const d = getDraft();
              d.proxy = { ...DEFAULT_PROXY_CONFIG, ...(d.proxy ?? {}), httpPort: n };
            },
            (n) => n >= 1 && n <= 65535,
          );
        },
        onProxyHttpsPortInput(val: string) {
          proxyHttpsPort = val;
          parseBoundedInt(
            val,
            (n) => {
              const d = getDraft();
              d.proxy = { ...DEFAULT_PROXY_CONFIG, ...(d.proxy ?? {}), httpsPort: n };
            },
            (n) => n >= 1 && n <= 65535,
          );
        },
        onRemotesTimeoutInput(val: string) {
          remotesTimeout = val;
          parseBoundedInt(
            val,
            (n) => {
              const d = getDraft();
              d.remotes = { ...DEFAULT_REMOTES_CONFIG, ...(d.remotes ?? {}), defaultTimeoutSec: n };
            },
            (n) => n >= 5 && n <= 600,
          );
        },
        onRetentionDraftChange(val: string) {
          retention = val;
          parseBoundedInt(
            val,
            (n) => (getDraft().backupRetention = n),
            (n) => n >= 1 && n <= 100,
          );
        },
      };
    },
  };
}
