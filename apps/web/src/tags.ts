export const MAX_TEST_TAGS = 20;

function normalizeTag(raw: string): string {
  return raw.trim().replace(/^#+/, '').trim().slice(0, 32);
}

export function parseTagInput(raw: string): string[] {
  return raw.split(/[,，\s]+/).map(normalizeTag).filter(Boolean);
}
