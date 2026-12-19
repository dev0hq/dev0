import type { ModuleSpec } from '../../lib/moduleTypes';

const reviewsModule: ModuleSpec = {
  id: 'reviews',
  label: 'Reviews',
  description: 'Read-only GitHub and GitLab PR/MR inbox via PAT in Credential Manager',
  icon: 'reviews',
  order: 80,
  defaultEnabled: true,
  keepAlive: true,
  load: () => import('./View.svelte'),
};

export default reviewsModule;
