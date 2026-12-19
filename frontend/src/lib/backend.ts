// Compatibility barrel composing core shell RPCs and per-domain module APIs.
// New modules should live under frontend/src/modules/<id>/api.ts and do NOT need to edit this file.
import { coreApi, runtimeApi } from './coreApi';
import { databaseApi } from '../modules/database/api';
import { httpApi } from '../modules/http/api';
import { logsApi } from '../modules/logs/api';
import { redisApi } from '../modules/redis/api';
import { reviewsApi } from '../modules/reviews/api';
import { servicesApi } from '../modules/services/api';
import { settingsApi } from '../modules/settings/api';
import { sitesApi } from '../modules/sites/api';
import { sshApi } from '../modules/ssh/api';
import { terminalApi } from '../modules/terminal/api';

export const backend = {
  ...coreApi,
  ...runtimeApi,
  ...servicesApi,
  ...sitesApi,
  ...logsApi,
  ...terminalApi,
  ...sshApi,
  ...databaseApi,
  ...redisApi,
  ...httpApi,
  ...reviewsApi,
  ...settingsApi,
};
