import { ExecutorError } from './types.js';

/** Local execution seats of this Bridge. A seat is held for one attempt; there is no queueing and no stealing. */
export class SeatPool {
  private readonly held = new Set<string>();
  constructor(readonly size = 1) {}
  acquire(attemptId: string): () => void {
    if (this.held.has(attemptId) || this.held.size >= this.size) throw new ExecutorError('seat_busy');
    this.held.add(attemptId);
    return () => { this.held.delete(attemptId); };
  }
  get busy() { return this.held.size; }
}
