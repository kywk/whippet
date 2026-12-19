export class ApiError extends Error {
  readonly code: string;
  readonly status: number;
  retryAfter = 0;

  constructor(message: string, code = 'NETWORK_ERROR', status = 0) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
  }
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return `${error.message}（${error.code}）`;
  return error instanceof Error ? error.message : '發生未知錯誤，請稍後重試。';
}
