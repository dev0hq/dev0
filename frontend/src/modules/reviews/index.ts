import type { ModuleSpec } from '../../lib/moduleTypes';

const reviewsModule: ModuleSpec = {
  id: 'reviews',
  label: 'Reviews',
  description: 'GitHub, GitLab, Bitbucket, Gitea, Forgejo, and Azure DevOps pull/merge request inbox',
  icon: 'reviews',
  order: 80,
  group: 'inspect',
  groupOrder: 20,
  defaultEnabled: true,
  keepAlive: true,
  badge: (ctx) => {
    const count = ctx.getData<number>('reviews:awaitingCount', 0);
    if (count <= 0) return null;
    return {
      text: count > 99 ? '99+' : String(count),
      tone: 'warn',
      title: `${count} awaiting review`,
    };
  },
  load: () => import('./View.svelte'),
};

export default reviewsModule;
