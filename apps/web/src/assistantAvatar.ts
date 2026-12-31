import { t } from './i18n';
import bourbon from './assets/assistant-avatars/bourbon.webp?no-inline';
import fleetfoot from './assets/assistant-avatars/fleetfoot.webp?no-inline';
import slingshot from './assets/assistant-avatars/slingshot.webp?no-inline';
import sounders from './assets/assistant-avatars/sounders.webp?no-inline';
import zorro from './assets/assistant-avatars/zorro.webp?no-inline';

export interface AssistantAvatar {
  readonly src: string;
  readonly name: string;
  readonly description: string;
}

const avatars: readonly AssistantAvatar[] = [
  { src: sounders, name: 'Sounders', get description() { return t('common.jumped1112MetersInA'); } },
  { src: slingshot, name: 'Slingshot', get description() { return t('common.aFormerGuinnessWorldRecordHolder'); } },
  { src: fleetfoot, name: 'Fleetfoot', get description() { return t('common.formallyCourtenayFleetfootOfPennyworthBest'); } },
  { src: bourbon, name: 'Bourbon', get description() { return t('common.bestInShowAtThe2020'); } },
  { src: zorro, name: 'Zorro', get description() { return t('common.theWhippetOfTheDeveloperBehind'); } },
];

// 以 session ID 作為 FNV-1a 的輸入，重開對話或換瀏覽器時仍會選到同一張。
export function avatarForSession(sessionId: string): AssistantAvatar {
  let hash = 2166136261;
  for (let i = 0; i < sessionId.length; i += 1) {
    hash = Math.imul(hash ^ sessionId.charCodeAt(i), 16777619);
  }
  return avatars[(hash >>> 0) % avatars.length];
}
