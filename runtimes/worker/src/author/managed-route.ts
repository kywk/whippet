import { AuthorError, type AuthorInput } from "./types.js";
import type { AuthorRuntime } from "./runtime.js";

// An author attempt always reaches its model through the Manager's relay to
// the Server: the Worker holds no provider key and no Corgi credential. The
// source (a direct model or a Corgi project) is chosen by the Server's route
// snapshot and only its harness engine is visible here. The snapshot must
// pin an engine that matches the runtime the Worker will actually use.
export function assertManagedRoute(input: AuthorInput, relayFlag: boolean): AuthorRuntime {
  const runtime = input.author.runtime;
  if (!relayFlag || !input.agentGateway || input.modelCredential || !runtime ||
      !input.author.companyAgent || runtime.engine !== input.author.companyAgent.harness) {
    throw new AuthorError("security_unavailable");
  }
  return runtime;
}
