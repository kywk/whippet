import { BridgeError } from './safety.js';
import { PrivateState } from './state.js';

export interface StoredCredential { schemaVersion: 1; baseURL: string; instanceId: string; installId: string; credential: string; generation: number; rotatedAt?: string }

/**
 * Credential store: a 0600 file in a 0700 directory (the same checks as tokens/journals).
 * An OS keychain backend can implement the same interface; none ships yet (see report).
 * The credential is never placed in argv, URLs or logs.
 */
export class CredentialStore {
  private readonly file: PrivateState;
  constructor(path: string) { this.file = new PrivateState(path); }
  read(): StoredCredential | undefined {
    const v = this.file.readAny(16 * 1024);
    if (!v) return;
    if (v.schemaVersion !== 1 || typeof v.baseURL !== 'string' || typeof v.instanceId !== 'string' || typeof v.installId !== 'string' ||
      typeof v.credential !== 'string' || !v.credential || !Number.isSafeInteger(v.generation)) throw new BridgeError('credential_unavailable');
    return v as StoredCredential;
  }
  /** Atomic replace. The old value is only superseded after the new file is fsynced. */
  write(value: StoredCredential) {
    this.file.lock();
    try { this.file.writeAny(value); } finally { this.file.unlock(); }
  }
}
