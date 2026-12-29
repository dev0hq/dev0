import { cachedFetch } from '../../lib/ttlCache';
import { logsApi } from '../../modules/logs/api';
import type { ErrorGroup, LogEntry, LogFilterPreset } from '../../lib/types';
import { fileBasename, MAX_MERGED_LOG_FILES } from './logsHelpers';

export interface LogsFileDeps {
  getMode: () => 'buffer' | 'file';
  setMode: (mode: 'buffer' | 'file') => void;
  onExpandReset: () => void;
  onLog?: (source: string, level: string, message: string) => void;
}

export function createLogsFileState(deps: LogsFileDeps) {
  let files = $state.raw<string[]>([]);
  let parsers = $state.raw<string[]>(['auto', 'plain', 'nginx', 'caddy', 'laravel', 'symfony', 'json']);
  let selectedFiles = $state.raw<string[]>([]);
  let selectedParser = $state('auto');
  let lineCap = $state(300);
  let fileEntries = $state.raw<LogEntry[]>([]);
  let loadingFile = $state(false);
  let listErr = $state('');
  let tailErr = $state('');
  let watchedFiles = $state.raw<string[]>([]);
  const watchedFile = $derived(watchedFiles[0] ?? '');
  let errorGroups = $state.raw<ErrorGroup[]>([]);
  let groupErr = $state('');
  let presets = $state.raw<LogFilterPreset[]>([]);
  let presetErr = $state('');
  let selectedPresetId = $state('');
  let savingPreset = $state(false);
  let v2Entries = $state.raw<LogEntry[] | null>(null);
  let v2Err = $state('');

  let destroyed = false;
  let loadFileSeq = 0;
  let v2Seq = 0;

  const selectedFile = $derived(selectedFiles[0] ?? '');
  const isMerged = $derived(selectedFiles.length > 1);

  async function refreshFiles(force = false) {
    listErr = '';
    try {
      const [nextFiles, nextParsers] = await Promise.all([
        cachedFetch('logs:files', 10_000, () => logsApi.listLogFiles(), force),
        cachedFetch('logs:parsers', 60_000, () => logsApi.listLogParsers(), force),
      ]);
      files = nextFiles;
      if (nextParsers.length > 0) parsers = nextParsers;
      const validSelected = selectedFiles.filter((f) => nextFiles.includes(f));
      if (validSelected.length > 0) {
        selectedFiles = validSelected.slice(0, MAX_MERGED_LOG_FILES);
      } else if (nextFiles.length > 0) {
        selectedFiles = [nextFiles[0]];
      } else {
        selectedFiles = [];
      }
    } catch (err) {
      listErr = String(err);
    }
  }

  async function loadFile(quiet = false) {
    deps.setMode('file');
    if (selectedFiles.length === 0) {
      fileEntries = [];
      loadingFile = false;
      return;
    }
    const seq = ++loadFileSeq;
    const targets = selectedFiles.slice(0, MAX_MERGED_LOG_FILES);
    const targetParser = selectedParser;
    const targetCap = lineCap;
    tailErr = '';
    if (!quiet) {
      loadingFile = true;
      deps.onExpandReset();
    }
    try {
      const next =
        targets.length === 1
          ? await logsApi.tailLogFile(targets[0], targetParser, targetCap)
          : await logsApi.tailMergedLogFiles(targets, targetCap);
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

  function selectSingleFile(path: string) {
    selectedFiles = path ? [path] : [];
    void loadFile(false);
  }

  function toggleMergedFile(path: string) {
    if (!path) return;
    if (selectedFiles.includes(path)) {
      if (selectedFiles.length <= 1) return;
      selectedFiles = selectedFiles.filter((f) => f !== path);
    } else {
      if (selectedFiles.length >= MAX_MERGED_LOG_FILES) return;
      selectedFiles = [...selectedFiles, path];
    }
    void loadFile(false);
  }

  async function restoreWatchPaths(paths: string[]) {
    const unique = Array.from(new Set(paths.map((p) => p.trim()).filter(Boolean))).slice(0, MAX_MERGED_LOG_FILES);
    if (unique.length === 0) return;
    selectedFiles = unique;
    await loadFile(false);
    const active: string[] = [];
    for (const p of unique) {
      try {
        await logsApi.watchLogFile(p, selectedParser);
        if (destroyed) {
          void logsApi.stopLogFileWatch(p);
          continue;
        }
        active.push(p);
      } catch {
        // Ignore individual missing/disallowed watch targets when restoring a set.
      }
    }
    if (!destroyed) {
      const prevExtras = watchedFiles.filter((p) => !active.includes(p));
      for (const prev of prevExtras) void logsApi.stopLogFileWatch(prev);
      watchedFiles = active;
      deps.onLog?.('logs', 'ok', `Restored ${active.length} watched log file(s)`);
    }
  }

  function switchToBuffer() {
    loadFileSeq++;
    deps.setMode('buffer');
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
    if (selectedFiles.length > 0) await loadFile(false);
    else {
      fileEntries = [];
      loadingFile = false;
    }
  }

  async function refreshCurrent() {
    await refreshFiles(true);
    if (deps.getMode() === 'file' && selectedFiles.length > 0) await loadFile(false);
  }

  async function toggleBackendWatch() {
    const targetFile = selectedFile;
    if (!targetFile) return;
    if (watchedFiles.includes(targetFile)) {
      try {
        await logsApi.stopLogFileWatch(targetFile);
      } catch {
        // Ignore teardown watch error.
      }
      if (!destroyed) {
        watchedFiles = watchedFiles.filter((p) => p !== targetFile);
        deps.onLog?.('logs', 'info', 'Stopped streaming log file into App events');
      }
      return;
    }
    if (watchedFiles.length > 0) {
      const prevList = [...watchedFiles];
      watchedFiles = [];
      for (const prevFile of prevList) {
        try {
          await logsApi.stopLogFileWatch(prevFile);
        } catch {
          // Ignore teardown watch error.
        }
      }
    }
    try {
      await logsApi.watchLogFile(targetFile, selectedParser);
      if (destroyed) {
        void logsApi.stopLogFileWatch(targetFile);
        return;
      }
      watchedFiles = [targetFile];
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
    }
  }

  async function savePreset(source: string, level: string, minLevelMode: boolean, search: string, customName = '') {
    const lvlLabel = minLevelMode && level !== 'all' ? `${level}+` : level;
    const nameParts = [source !== 'all' ? source : 'all', lvlLabel !== 'all' ? lvlLabel : 'all'];
    if (search.trim()) nameParts.push(search.trim().slice(0, 18));
    const name = customName.trim() || nameParts.join(' / ');
    savingPreset = true;
    presetErr = '';
    try {
      const saved = await logsApi.saveLogFilterPreset({
        id: '',
        name,
        source,
        level,
        minLevel: minLevelMode ? level : '',
        search,
      });
      await refreshPresets();
      selectedPresetId = saved.id;
    } catch (err) {
      presetErr = String(err);
    } finally {
      savingPreset = false;
    }
  }

  async function removePresetById(id: string) {
    if (!id) return;
    presetErr = '';
    try {
      await logsApi.deleteLogFilterPreset(id);
      if (selectedPresetId === id) selectedPresetId = '';
      await refreshPresets();
    } catch (err) {
      presetErr = String(err);
    }
  }

  function clearV2Query() {
    v2Seq++;
    v2Entries = null;
    v2Err = '';
  }

  async function runV2Query(query: string, source: string, level: string, minLevelMode: boolean) {
    const seq = ++v2Seq;
    try {
      const res = await logsApi.queryLogsV2({
        query: query.trim(),
        source: source !== 'all' ? source : '',
        level: !minLevelMode && level !== 'all' ? level : '',
        minLevel: minLevelMode && level !== 'all' ? level : '',
        limit: 500,
      });
      if (seq === v2Seq) {
        v2Entries = res.entries ?? [];
        v2Err = res.error ?? '';
      }
    } catch (err) {
      if (seq === v2Seq) {
        v2Entries = [];
        v2Err = String(err);
      }
    }
  }

  function dispose() {
    destroyed = true;
    const toStop = [...watchedFiles];
    watchedFiles = [];
    for (const p of toStop) void logsApi.stopLogFileWatch(p);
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
      selectedFiles = v ? [v] : [];
    },
    get selectedFiles() {
      return selectedFiles;
    },
    get isMerged() {
      return isMerged;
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
    get v2Entries() {
      return v2Entries;
    },
    get v2Err() {
      return v2Err;
    },
    refreshFiles,
    loadFile,
    selectSingleFile,
    toggleMergedFile,
    restoreWatchPaths,
    switchToBuffer,
    switchToFile,
    refreshCurrent,
    toggleBackendWatch,
    refreshPresets,
    refreshGroups,
    savePreset,
    removePresetById,
    runV2Query,
    clearV2Query,
    dispose,
  };
}
