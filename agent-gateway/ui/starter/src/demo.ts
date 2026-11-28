import type { AgentTask, TaskClient } from '@agent-gateway/ui';

export type DemoOutcome = 'succeeded' | 'failed';
export interface StarterTask extends AgentTask { title: string }
export interface StarterClient extends TaskClient {
  list(signal: AbortSignal): Promise<StarterTask[]>;
  submit(title: string, outcome: DemoOutcome): Promise<StarterTask>;
}

export function createDemoClient(): StarterClient {
  const updatedAt = new Date().toISOString();
  const examples: StarterTask[] = [
    { id: 'example-queue', title: '彙整交接紀錄', status: 'queued', reason: '等候可用的執行節點。', updatedAt },
    { id: 'example-run', title: '整理每週進度', status: 'running', reason: '已分配到執行節點。', attempt: 'example-attempt', updatedAt },
    { id: 'example-error', title: '讀取匯入資料', status: 'failed', reason: '來源缺少必要欄位。請確認資料格式後重新送出。', updatedAt },
  ];
  const submitted: { id: string; title: string; created: number; outcome: DemoOutcome }[] = [];

  function tasks(): StarterTask[] {
    const now = Date.now();
    return [...submitted.map(({ id, title, created, outcome }): StarterTask => {
      const delay = now - created;
      const status = delay < 2400 ? 'queued' : delay < 6600 ? 'running' : outcome;
      const offset = status === 'queued' ? 0 : status === 'running' ? 2400 : 6600;
      return {
        id, title, status, attempt: delay < 2400 ? undefined : `${id}:attempt`,
        updatedAt: new Date(created + offset).toISOString(),
        reason: status === 'queued' ? '等候執行節點。' :
          status === 'failed' ? '示範執行失敗。請嘗試送出另一筆任務。' : undefined,
      };
    }), ...examples];
  }

  return {
    async list(signal) {
      signal.throwIfAborted();
      return tasks();
    },
    async getTask(id, signal) {
      signal.throwIfAborted();
      const task = tasks().find(item => item.id === id);
      if (!task) throw new Error('找不到這筆任務。請返回任務清單。');
      return task;
    },
    async submit(title, outcome) {
      submitted.unshift({ id: `demo-${submitted.length + 1}`, title, created: Date.now(), outcome });
      return tasks()[0];
    },
  };
}
