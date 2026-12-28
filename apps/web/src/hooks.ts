import { useCallback, useEffect, useReducer, useState } from 'react';
import { errorMessage } from './api';

// 週期更新多半沒有變動；沿用原物件，避免整棵畫面重算。資料皆為 JSON 回應。
function sameData(current: unknown, next: unknown): boolean {
  return current !== undefined && JSON.stringify(current) === JSON.stringify(next);
}

export function useResource<T>(load: (signal: AbortSignal) => Promise<T>, keepPreviousData = false,
  recoverDataOnError?: (current: T | undefined, error: unknown) => T | undefined) {
  const [state, setState] = useState<{ data?: T; loading: boolean; error?: string }>({ loading: true });
  const [revision, retry] = useReducer((value: number) => value + 1, 0);
  const updateData = useCallback((update: (current: T | undefined) => T | undefined) => {
    setState((current) => ({ ...current, data: update(current.data) }));
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    setState((current) => ({ loading: true, data: keepPreviousData ? current.data : undefined }));
    load(controller.signal).then(
      (data) => { if (!controller.signal.aborted) setState((current) => ({ data: keepPreviousData && sameData(current.data, data) ? current.data : data, loading: false })); },
      (error: unknown) => {
        if (controller.signal.aborted) return;
        setState((current) => ({ loading: false, error: errorMessage(error), data: recoverDataOnError?.(current.data, error) }));
      },
    );
    return () => controller.abort();
  }, [load, revision, keepPreviousData, recoverDataOnError]);
  return { ...state, retry, updateData };
}
