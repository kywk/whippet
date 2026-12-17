import { BridgeError } from './safety.js';

/** The five main skills a Bridge may serve. Anything else is refused outright. */
export const MAIN_SKILLS = ['workspace-author', 'usecase-planner', 'test-author', 'module-authoring', 'acceptance-summary'] as const;
export type MainSkill = typeof MAIN_SKILLS[number];
/** Auxiliary skills only ride along with a main skill as references; they are never claimable by themselves. */
export const AUXILIARY: Record<string, MainSkill[]> = {
  'playwright-authoring': ['test-author', 'module-authoring'],
  'catalog-reuse': ['module-authoring', 'usecase-planner'],
  'usecase-healer': ['usecase-planner', 'test-author'],
  'custom-report': ['test-author'],
  'external-mcp': ['test-author'],
};
export const ROLE_SKILLS: Record<string, readonly MainSkill[]> = {
  'workspace-setup': ['workspace-author'],
  'qa-author': ['usecase-planner', 'test-author', 'module-authoring', 'acceptance-summary'],
};
export type HostKind = 'mcp' | 'a2a' | 'cli';
/** Install-time registration: which approved host target serves which main skill. Never from task data. */
export type SkillRoutes = Partial<Record<MainSkill, { host: HostKind; target: string }>>;

export const isMainSkill = (v: unknown): v is MainSkill => typeof v === 'string' && (MAIN_SKILLS as readonly string[]).includes(v);

/** Resolve skill -> registered host target. Role/skill mismatch, unknown skill or unregistered skill => host_rejected. */
export function routeSkill(routes: SkillRoutes, role: string, skillId: string): { host: HostKind; target: string; skill: MainSkill } {
  if (!isMainSkill(skillId)) throw new BridgeError('unsupported_skill');
  if (!ROLE_SKILLS[role]?.includes(skillId)) throw new BridgeError('host_rejected');
  const route = routes[skillId];
  if (!route) throw new BridgeError('unsupported_skill');
  return { ...route, skill: skillId };
}
export function auxiliaryFor(skill: MainSkill): string[] { return Object.entries(AUXILIARY).filter(([, mains]) => mains.includes(skill)).map(([name]) => name); }
