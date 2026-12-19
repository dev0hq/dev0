import * as wailsProfiles from '../../../wailsjs/go/app/ProfilesAPI';
import type { config as wconfig } from '../../../wailsjs/go/models';
import { FALLBACK_BOOT } from '../../lib/coreApi';
import { invoke } from '../../lib/invoke';
import type { Config, StackProfile } from '../../lib/types';

export const settingsApi = {
  exportProfile: () => invoke<string>('ProfilesAPI', 'ExportProfile', () => wailsProfiles.ExportProfile(), () => JSON.stringify(FALLBACK_BOOT.config, null, 2)),
  saveStackProfile: (profile: StackProfile) =>
    invoke<Config>('ProfilesAPI', 'SaveStackProfile', () => wailsProfiles.SaveStackProfile(profile as wconfig.StackProfile)),
  deleteStackProfile: (name: string) => invoke<Config>('ProfilesAPI', 'DeleteStackProfile', () => wailsProfiles.DeleteStackProfile(name)),
  applyStackProfile: (name: string) => invoke<Config>('ProfilesAPI', 'ApplyStackProfile', () => wailsProfiles.ApplyStackProfile(name)),
  exportEncryptedProfile: (passphrase: string) => invoke<string>('ProfilesAPI', 'ExportEncryptedProfile', () => wailsProfiles.ExportEncryptedProfile(passphrase)),
  importEncryptedProfile: (blob: string, passphrase: string) =>
    invoke<Config>('ProfilesAPI', 'ImportEncryptedProfile', () => wailsProfiles.ImportEncryptedProfile(blob, passphrase)),
};
