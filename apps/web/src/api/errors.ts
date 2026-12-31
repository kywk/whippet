import { t } from '../i18n';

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
  if (error instanceof ApiError) return t('api.messageCodeFormat', { message: error.message, code: error.code });
  return error instanceof Error ? error.message : t('api.anUnknownErrorOccurredTryAgain');
}
