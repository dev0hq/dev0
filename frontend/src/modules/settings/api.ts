import * as wailsProfiles from '../../../bindings/github.com/dev0hq/dev0/internal/app/profilesapi';
import type * as wconfig from '../../../bindings/github.com/dev0hq/dev0/internal/config/models';
import { invoke } from '../../lib/invoke';
import type { Config, StackProfile } from '../../lib/types';

export const settingsApi = {
  exportProfile: () =>
    invoke<string>(
      'ProfilesAPI',
      'ExportProfile',
      () => wailsProfiles.ExportProfile(),
      () => import('../../lib/fallbackBoot').then((m) => JSON.stringify(m.FALLBACK_BOOT.config, null, 2)),
    ),
  importProfile: (rawJson: string) =>
    invoke<Config>('ProfilesAPI', 'ImportProfile', () => wailsProfiles.ImportProfile(rawJson)),
  saveStackProfile: (profile: StackProfile) =>
    invoke<Config>('ProfilesAPI', 'SaveStackProfile', () =>
      wailsProfiles.SaveStackProfile(profile as unknown as wconfig.StackProfile),
    ),
  deleteStackProfile: (name: string) =>
    invoke<Config>('ProfilesAPI', 'DeleteStackProfile', () => wailsProfiles.DeleteStackProfile(name)),
  applyStackProfile: (name: string) =>
    invoke<Config>('ProfilesAPI', 'ApplyStackProfile', () => wailsProfiles.ApplyStackProfile(name)),
  exportEncryptedProfile: (passphrase: string) =>
    invoke<string>('ProfilesAPI', 'ExportEncryptedProfile', () => wailsProfiles.ExportEncryptedProfile(passphrase)),
  importEncryptedProfile: (blob: string, passphrase: string) =>
    invoke<Config>('ProfilesAPI', 'ImportEncryptedProfile', () =>
      wailsProfiles.ImportEncryptedProfile(blob, passphrase),
    ),
};
