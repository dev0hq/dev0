import type { ModuleSpec, ShellContext } from '../../lib/moduleTypes';
import { coreApi, runtimeApi } from '../../lib/coreApi';

interface DoctorIssueCounts {
  err: number;
  warn: number;
}

async function refreshDoctorHealth(ctx: ShellContext) {
  if (!coreApi.isDesktop()) return;
  await ctx.runDeduped('doctor-health', async () => {
    try {
      const report = await runtimeApi.runDoctor();
      let err = 0;
      let warn = 0;
      for (const chk of report.checks ?? []) {
        if (chk.status === 'err') err++;
        else if (chk.status === 'warn') warn++;
      }
      ctx.setData<DoctorIssueCounts>('doctorIssues', { err, warn });
    } catch {
      // Keep last known doctor health state on transient error.
    }
  });
}

const settingsModule: ModuleSpec = {
  id: 'settings',
  label: 'Settings',
  description: 'Theme, density, modules, config.json, services.d manifests, directories',
  icon: 'settings',
  order: 999,
  defaultEnabled: true,
  pinnedBottom: true,
  required: true,
  load: () => import('./View.svelte'),
  commands: (ctx) => [
    {
      id: 'run-doctor',
      label: 'Run dev0 doctor diagnostics',
      group: 'Diagnostics',
      keywords: ['doctor', 'health', 'diagnostics', 'check'],
      action: () => ctx.openModal('doctor'),
    },
    {
      id: 'open-base',
      label: 'Open dev0 config folder',
      group: 'Directory',
      action: () => coreApi.openPath('base'),
    },
  ],
  statusItems: [
    {
      id: 'doctor-issues',
      order: 85,
      tone: (ctx) => {
        const counts = ctx.getData<DoctorIssueCounts>('doctorIssues', { err: 0, warn: 0 });
        return counts.err > 0 ? 'err' : 'warn';
      },
      visible: (ctx) => {
        const counts = ctx.getData<DoctorIssueCounts>('doctorIssues', { err: 0, warn: 0 });
        return counts.err + counts.warn > 0;
      },
      tooltip: () => 'Open dev0 doctor diagnostics',
      label: (ctx) => {
        const counts = ctx.getData<DoctorIssueCounts>('doctorIssues', { err: 0, warn: 0 });
        const total = counts.err + counts.warn;
        return `Doctor: ${total} ${total === 1 ? 'issue' : 'issues'}`;
      },
      onClick: (ctx) => ctx.openModal('doctor'),
    },
  ],
  modals: [{ id: 'doctor', load: () => import('./DoctorModalHost.svelte') }],
  onBoot: (ctx) => {
    void refreshDoctorHealth(ctx);
    ctx.on('doctor:refresh', () => void refreshDoctorHealth(ctx));
    ctx.on('shell:refresh', () => void refreshDoctorHealth(ctx));
  },
};

export default settingsModule;
