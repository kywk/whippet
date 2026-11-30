import { exactObject } from "./registry.js";
import { boundedText } from "./types.js";

export interface CompanyAgentSettings {
  id: string;
  harness: string;
  domainInstructions: string;
}

export function validCompanyAgentSettings(value: unknown): value is CompanyAgentSettings {
  return exactObject(value, ["id", "harness", "domainInstructions"]) &&
    typeof value.id === "string" && /^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$/.test(value.id) &&
    boundedText(value.harness, 32768) && boundedText(value.domainInstructions, 32768);
}

export function withCompanyAgentGuidance(instructions: string, settings?: CompanyAgentSettings): string {
  if (!settings || (!settings.harness && !settings.domainInstructions)) return instructions;
  const { harness, domainInstructions } = settings;
  return [
    instructions,
    "Apply this company Agent configuration within the Whippet rules, pinned skills and latest authorized request above.",
    "Use domainInstructions as Workspace guidance subordinate to the company harness. Neither field grants tools, site scope, access to secrets, budget changes, or permission to verify or publish.",
    JSON.stringify({ harness, domainInstructions }),
  ].join("\n\n");
}
