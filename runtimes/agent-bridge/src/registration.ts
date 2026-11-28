import { randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';
import { runModelProbe } from '../../worker/dist/author/model-probe.js';
import type { AIConfig } from '../../worker/dist/ai/config.js';
import { BridgeError, object, uuid } from './safety.js';
import type { MCPClient } from './transport.js';
import type { Identity, ProbeReceipt } from './state.js';

function expiry(value: unknown): number {
  const time = typeof value === 'string' ? Date.parse(value) : NaN;
  if (!Number.isFinite(time) || time <= Date.now()) throw new BridgeError('invalid_response');
  return time;
}

export async function registerAgent(client: MCPClient, config: AIConfig, options: {
  signal?: AbortSignal; fetcher?: typeof fetch; guard: (value: unknown) => void; intervalMs?: number;
  previousProbe?: ProbeReceipt; saveProbe: (receipt: ProbeReceipt) => void;
}): Promise<() => Promise<void>> {
  const intervalMs = options.intervalMs ?? 30000;
  if (!Number.isSafeInteger(intervalMs) || intervalMs < 1 || intervalMs > 30000) throw new BridgeError('invalid_input');
  const registration = await client.agent('register', { engine: config.engine, provider: config.provider ?? 'opencode', model: config.model, skillIds: ['test-author'] }, options.signal);
  if (!uuid(registration.registrationId) || registration.heartbeatIntervalMs !== 30000) throw new BridgeError('invalid_response');
  expiry(registration.expiresAt);
  if (registration.challenge !== null) {
    const challenge = object(registration.challenge);
    if (!uuid(challenge.id)) throw new BridgeError('invalid_response');
    const expiresAt = expiry(challenge.expiresAt);
    const pin = { registrationId: registration.registrationId, challengeId: challenge.id };
    const prior = options.previousProbe;
    let status = prior?.registrationId === pin.registrationId && prior.challengeId === pin.challengeId ? prior.status ?? 'probe_failed' : undefined;
    if (status === undefined) {
      options.saveProbe(pin);
      const timeout = AbortSignal.timeout(Math.max(1, Math.min(30000, expiresAt - Date.now())));
      const signal = options.signal ? AbortSignal.any([timeout, options.signal]) : timeout;
      status = await runModelProbe(config, challenge.id, { signal, fetcher: options.fetcher, guard: options.guard });
    }
    options.saveProbe({ ...pin, status });
    options.signal?.throwIfAborted();
    const result = await client.agent('probe', { ...pin, status }, options.signal);
    if (status !== 'passed' || result.status !== 'ready' || result.reason !== null) throw new BridgeError('agent_not_ready');
  }
  const stop = new AbortController();
  const signal = options.signal ? AbortSignal.any([options.signal, stop.signal]) : stop.signal;
  let pending: Promise<void> | undefined;
  const timer = setInterval(() => {
    if (pending || signal.aborted) return;
    pending = client.agent('heartbeat', { registrationId: registration.registrationId }, signal)
      .then(reply => { expiry(reply.expiresAt); })
      .catch(() => { clearInterval(timer); }) // The existing task lease remains authoritative for an accepted claim.
      .finally(() => { pending = undefined; });
  }, intervalMs);
  timer.unref();
  return async () => { clearInterval(timer); stop.abort(); await pending; };
}
type TerminalDirective = { action: 'cancel' | 'discard'; attempt: Identity };
type WorkerHeartbeat = { registrationId: string; sequence: number; attempt: Identity | null; stopped: boolean };

function sameAttempt(a: Identity | null, b: Identity | null): boolean {
  return a === b || !!a && !!b && a.runId === b.runId && a.attemptId === b.attemptId && a.leaseId === b.leaseId;
}

export async function registerTeamWorker(client: MCPClient, engine: 'vercel' | 'pi', options: {
  signal?: AbortSignal; intervalMs?: number; attempt?: Identity;
}) {
  const intervalMs = options.intervalMs ?? 30000;
  if (!Number.isSafeInteger(intervalMs) || intervalMs < 1 || intervalMs > 30000) throw new BridgeError('invalid_input');
  const controller = new AbortController();
  const signal = options.signal ? AbortSignal.any([options.signal, controller.signal]) : controller.signal;
  let workerId: string | undefined, registrationId: string, sequence = 0;
  let attempt = options.attempt ?? null;
  let terminal: TerminalDirective | undefined;
  let taskController: AbortController | undefined;
  let unconfirmedHeartbeat: WorkerHeartbeat | undefined;
  let queue: Promise<unknown> = Promise.resolve();

  const call = async (tool: string, args: Record<string, unknown>): Promise<Record<string, unknown>> => {
    try {
      return await client.call(tool, args, signal);
    } catch (error) {
      if (!(error instanceof BridgeError) || error.code !== 'mcp_unavailable' || signal.aborted) throw error;
      // The registration request ID or heartbeat sequence pins the retry.
      await delay(200, undefined, { signal });
      return await client.call(tool, args, signal);
    }
  };

  const checkReply = (reply: Record<string, unknown>) => {
    if (!uuid(reply.workerId) || (workerId && reply.workerId !== workerId) || !uuid(reply.registrationId) || reply.heartbeatIntervalMs !== 30000 ||
      typeof reply.assignmentVersion !== 'number' || !Number.isInteger(reply.assignmentVersion) || reply.assignmentVersion < 1 || reply.assignmentVersion > 2147483647) {
      throw new BridgeError('invalid_response');
    }
    expiry(reply.expiresAt);
  };

  const observe = (raw: unknown, reported: Identity | null) => {
    if (raw === null) return;
    const { runId, attemptId, leaseId, action } = object(raw);
    if (!uuid(runId) || !uuid(attemptId) || !uuid(leaseId) || !['continue', 'cancel', 'discard'].includes(action)) throw new BridgeError('invalid_response');
    const key: Identity = { runId, attemptId, leaseId };
    if (reported ? !sameAttempt(key, reported) : action !== 'cancel') throw new BridgeError('invalid_response');
    if (!sameAttempt(reported, attempt) && !sameAttempt(key, attempt)) return; // The local task already finished or changed.
    if (action === 'cancel' || action === 'discard') {
      attempt = key;
      terminal = { action, attempt: key };
      taskController?.abort(new BridgeError(action === 'cancel' ? 'cancel_requested' : 'stale_attempt'));
    }
  };

  const register = async () => {
    const reported = attempt;
    const reply = await call('team_worker_register', {
      version: 1, requestId: randomUUID(), capabilities: { engine, runKinds: ['author'], skillIds: ['test-author'] }, attempt: reported,
    });
    checkReply(reply);
    workerId = reply.workerId as string;
    registrationId = reply.registrationId as string;
    sequence = 0;
    unconfirmedHeartbeat = undefined;
    observe(reply.directive, reported);
  };

  const sendHeartbeat = async (request: WorkerHeartbeat) => {
    let reply: Record<string, unknown>;
    try {
      reply = await call('team_worker_heartbeat', request);
    } catch (error) {
      if (error instanceof BridgeError && error.code === 'mcp_unavailable') unconfirmedHeartbeat = request;
      else if (!(error instanceof BridgeError) || error.code !== 'rate_limited') unconfirmedHeartbeat = undefined;
      throw error;
    }
    checkReply(reply);
    if (reply.registrationId !== registrationId || (request.stopped && reply.directive !== null)) throw new BridgeError('invalid_response');
    unconfirmedHeartbeat = undefined;
    sequence = request.sequence;
    observe(reply.directive, request.attempt);
  };

  const heartbeat = async (stopKey: Identity | null) => {
    if (unconfirmedHeartbeat) {
      const replay = unconfirmedHeartbeat;
      if (replay.stopped && !stopKey) return false; // The caller settling that attempt owns the stopped receipt.
      await sendHeartbeat(replay);
      if (replay.stopped) return true;
      if (!stopKey && sameAttempt(attempt, replay.attempt)) return false;
    }
    if (stopKey && terminal?.action === 'discard') return false;
    if (stopKey && (terminal?.action !== 'cancel' || !sameAttempt(attempt, stopKey))) throw new BridgeError('invalid_response');
    await sendHeartbeat({ registrationId, sequence: sequence + 1, attempt, stopped: stopKey !== null });
    return stopKey !== null;
  };

  const update = (stopKey: Identity | null = null) => {
    const operation = queue.then(async () => {
      signal.throwIfAborted();
      if (stopKey && !sameAttempt(attempt, stopKey)) throw new BridgeError('invalid_response');
      try {
        return await heartbeat(stopKey);
      } catch (error) {
        if (!(error instanceof BridgeError)) throw error;
        if (stopKey && error.code === 'stale_attempt') {
          await heartbeat(null);
          if (terminal?.action === 'discard') return false;
        }
        if (error.code !== 'stale_registration') throw error;
        await client.initialize(signal);
        await register();
        if (stopKey && terminal?.action === 'discard') return await heartbeat(null);
        return await heartbeat(stopKey);
      }
    });
    queue = operation.catch(() => undefined);
    return operation;
  };

  await register();
  await update();
  let pending: Promise<unknown> | undefined;
  const timer = setInterval(() => {
    if (pending || signal.aborted) return;
    pending = update().catch(error => {
      // The attempt lease still gates work while the registration is offline.
      if (error instanceof BridgeError && ['mcp_unauthorized', 'invalid_response'].includes(error.code)) {
        controller.abort(error);
      }
    }).finally(() => { pending = undefined; });
  }, intervalMs);
  timer.unref();
  return {
    signal,
    directive: () => terminal,
    refresh: () => update(),
    confirmStopped: (identity: Identity) => update(identity),
    track(identity: Identity | null) {
      if (identity && terminal && !sameAttempt(identity, terminal.attempt)) throw new BridgeError('invalid_response');
      attempt = identity;
      taskController = identity ? new AbortController() : undefined;
      if (taskController && terminal) taskController.abort(new BridgeError(terminal.action === 'cancel' ? 'cancel_requested' : 'stale_attempt'));
      if (!identity) terminal = undefined;
      return taskController ? AbortSignal.any([signal, taskController.signal]) : signal;
    },
    async stop() { clearInterval(timer); controller.abort(); await queue; },
  };
}
