import { cachedFetch } from '../../lib/ttlCache';
import { logsApi } from '../../modules/logs/api';
import type { ErrorGroup, LogEntry, LogFilterPreset } from '../../lib/types';
import { fileBasename } from './logsHelpers';

export interface LogsFileDeps {
  getMode: () => 'buffer' | 'file';
  setMode: (mode: 'buffer' | 'file') => void;
  onExpandReset: () => void;
  onLog?: (source: string, level: string, message: string) => void;
}

export function createLogsFileState(deps: LogsFileDeps) {
  let files = $state.raw<string[]>([]);
  let parsers = $state.raw<string[]>(['plain', 'nginx', 'laravel', 'json']);
  let selectedFile = $state('');
  let selectedParser = $state('plain');
  let lineCap = $state(300);
  let autoTail = $state(false);
  let fileEntries = $state.raw<LogEntry[]>([]);
  let loadingFile = $state(false);
  let listErr = $state('');
  let tailErr = $state('');
  let watchedFile = $state('');
  let errorGroups = $state.raw<ErrorGroup[]>([]);
  let groupErr = $state('');
  let presets = $state.raw<LogFilterPreset[]>([]);
  let presetErr = $state('');
  let selectedPresetId = $state('');
  let savingPreset = $state(false);

  let destroyed = false;
  let loadFileSeq = 0;
  let tailTimer: ReturnType<typeof setInterval> | undefined;

  function stopAutoTail() {
    if (tailTimer) {
      clearInterval(tailTimer);
      tailTimer = undefined;
    }
  }

  function syncAutoTail() {
    stopAutoTail();
    if (deps.getMode() === 'file' && autoTail && selectedFile) {
      tailTimer = setInterval(() => void loadFile(true), 3000);
    }
    return stopAutoTail;
  }

  async function refreshFiles(force = false) {
    listErr = '';
    try {
      const [nextFiles, nextParsers] = await Promise.all([
        cachedFetch('logs:files', 10_000, () => logsApi.listLogFiles(), force),
        cachedFetch('logs:parsers', 60_000, () => logsApi.listLogParsers(), force),
      ]);
      files = nextFiles;
      if (nextParsers.length > 0) parsers = nextParsers;
      if (files.length > 0 && (!selectedFile || !files.includes(selectedFile))) selectedFile = files[0];
    } catch (err) {
      listErr = String(err);
    }
  }

  async function loadFile(quiet = false) {
    deps.setMode('file');
    if (!selectedFile) {
      fileEntries = [];
      loadingFile = false;
      return;
    }
    const seq = ++loadFileSeq;
    const targetFile = selectedFile;
    const targetParser = selectedParser;
    const targetCap = lineCap;
    tailErr = '';
    if (!quiet) {
      loadingFile = true;
      deps.onExpandReset();
    }
    try {
      const next = await logsApi.tailLogFile(targetFile, targetParser, targetCap);
      if (seq !== loadFileSeq || deps.getMode() !== 'file') return;
      fileEntries = next;
    } catch (err) {
      if (seq !== loadFileSeq || deps.getMode() !== 'file') return;
      if (!quiet) fileEntries = [];
      tailErr = String(err);
    } finally {
      if (seq === loadFileSeq && !quiet) loadingFile = false;
    }
  }

  function switchToBuffer() {
    loadFileSeq++;
    deps.setMode('buffer');
    autoTail = false;
    loadingFile = false;
    tailErr = '';
    fileEntries = [];
    deps.onExpandReset();
  }

  async function switchToFile() {
    deps.setMode('file');
    deps.onExpandReset();
    tailErr = '';
    if (files.length === 0) await refreshFiles();
    if (selectedFile) await loadFile(false);
    else {
      fileEntries = [];
      loadingFile = false;
    }
  }

  async function refreshCurrent() {
    await refreshFiles(true);
    if (deps.getMode() === 'file' && selectedFile) await loadFile(false);
  }

  async function toggleBackendWatch() {
    const targetFile = selectedFile;
    if (!targetFile) return;
    if (watchedFile === targetFile) {
      try {
        await logsApi.stopLogFileWatch(targetFile);
      } catch {
        // Ignore teardown watch error.
      }
      if (!destroyed) {
        watchedFile = '';
        deps.onLog?.('logs', 'info', 'Stopped streaming log file into App events');
      }
      return;
    }
    if (watchedFile) {
      const prevFile = watchedFile;
      watchedFile = '';
      try {
        await logsApi.stopLogFileWatch(prevFile);
      } catch {
        // Ignore teardown watch error.
      }
    }
    try {
      await logsApi.watchLogFile(targetFile, selectedParser);
      if (destroyed) {
        void logsApi.stopLogFileWatch(targetFile);
        return;
      }
      watchedFile = targetFile;
      deps.onLog?.('logs', 'ok', `Streaming ${fileBasename(targetFile)} into App events`);
    } catch (err) {
      if (!destroyed) tailErr = String(err);
    }
  }

  async function refreshPresets() {
    presetErr = '';
    try {
      presets = await logsApi.listLogFilterPresets();
    } catch (err) {
      presetErr = String(err);
      deps.onLog?.('logs', 'warn', `Failed to load log filter presets: ${presetErr}`);
    }
  }

  async function refreshGroups(source: string, level: string, minLevelMode: boolean, debouncedSearch: string) {
    groupErr = '';
    try {
      const minLvl = minLevelMode ? level : level === 'err' ? 'err' : '';
      const raw = await logsApi.groupLogEntries(source, minLvl, debouncedSearch, 500);
      errorGroups = !minLevelMode && level !== 'all' ? raw.filter((g) => g.level === level) : raw;
    } catch (err) {
      errorGroups = [];
      groupErr = String(err);
      deps.onLog?.('logs', 'warn', `Failed to group log entries: ${groupErr}`);
    }
  }

  async function savePreset(source: string, level: string, minLevelMode: boolean, search: string) {
    const nameParts = [source !== 'all' ? source : 'all', level !== 'all' ? level : 'all'];
    if (search.trim()) nameParts.push(search.trim().slice(0, 18));
    savingPreset = true;
    presetErr = '';
    try {
      const saved = await logsApi.saveLogFilterPreset({
        id: '',
        name: nameParts.join(' · '),
        source,
        level,
        minLevel: minLevelMode ? level : '',
        search,
      });
      await refreshPresets();
      selectedPresetId = saved.id;
      deps.onLog?.('logs', 'ok', `Saved log preset "${saved.name}"`);
    } catch (err) {
      presetErr = String(err);
      deps.onLog?.('logs', 'err', `Failed to save preset: ${presetErr}`);
    } finally {
      savingPreset = false;
    }
  }

  async function removeSelectedPreset() {
    if (!selectedPresetId) return;
    presetErr = '';
    try {
      await logsApi.deleteLogFilterPreset(selectedPresetId);
      selectedPresetId = '';
      await refreshPresets();
    } catch (err) {
      presetErr = String(err);
      deps.onLog?.('logs', 'err', `Failed to delete preset: ${presetErr}`);
    }
  }

  function dispose() {
    destroyed = true;
    if (watchedFile) void logsApi.stopLogFileWatch(watchedFile);
    stopAutoTail();
  }

  return {
    get files() {
      return files;
    },
    get parsers() {
      return parsers;
    },
    get selectedFile() {
      return selectedFile;
    },
    set selectedFile(v: string) {
      selectedFile = v;
    },
    get selectedParser() {
      return selectedParser;
    },
    set selectedParser(v: string) {
      selectedParser = v;
    },
    get lineCap() {
      return lineCap;
    },
    set lineCap(v: number) {
      lineCap = v;
    },
    get autoTail() {
      return autoTail;
    },
    set autoTail(v: boolean) {
      autoTail = v;
    },
    get fileEntries() {
      return fileEntries;
    },
    get loadingFile() {
      return loadingFile;
    },
    get listErr() {
      return listErr;
    },
    get tailErr() {
      return tailErr;
    },
    get watchedFile() {
      return watchedFile;
    },
    get errorGroups() {
      return errorGroups;
    },
    get groupErr() {
      return groupErr;
    },
    get presets() {
      return presets;
    },
    get presetErr() {
      return presetErr;
    },
    get selectedPresetId() {
      return selectedPresetId;
    },
    set selectedPresetId(v: string) {
      selectedPresetId = v;
    },
    get savingPreset() {
      return savingPreset;
    },
    syncAutoTail,
    refreshFiles,
    loadFile,
    switchToBuffer,
    switchToFile,
    refreshCurrent,
    toggleBackendWatch,
    refreshPresets,
    refreshGroups,
    savePreset,
    removeSelectedPreset,
    dispose,
  };
}
