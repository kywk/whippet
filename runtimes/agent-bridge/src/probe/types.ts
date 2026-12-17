/** Wire shapes of B/check-in probes[] and B/probes/{id}/result (contracts/agent-access-v1.md §2). */
export interface ProbeDirectory { mode: 'existing' | 'isolated'; rootId?: string; relativePath?: string; access: 'read' | 'read_write' }
export interface ProbeSite { origin: string; path: string; marker?: string; loginDependent: boolean }
export interface ProbeChallenge {
  probeId: string; workspaceId: string; challenge: string; expiresAt: string; environmentHash: string;
  scopeRevision: number; policyRevision: number; directory: ProbeDirectory; sites: ProbeSite[];
}
export interface DirectoryFacts {
  rootRegistered: boolean; exists: boolean; escaped: boolean; readable: boolean;
  writeAttempted: boolean; writable: boolean; cleaned: boolean; reason?: string;
}
export interface SiteFacts {
  origin: string; finalOrigin: string; status: number; markerChecked: boolean; markerFound: boolean; redirectedOut: boolean; reason?: string;
}
export interface BrowserFacts { name: string; version: string; launched: boolean; closed: boolean; reason?: string }
/** Facts only: no file names, directory entries, page text, cookies or URLs beyond the approved origin. */
export interface ProbeResult {
  challenge: string; environmentHash: string; scopeRevision: number; durationMs: number;
  browser: BrowserFacts; versions: { bridge: string; playwright: string; node: string };
  directory: DirectoryFacts; sites: SiteFacts[];
}
