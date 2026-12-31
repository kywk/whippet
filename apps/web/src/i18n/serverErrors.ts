import { locale } from '.';

/**
 * Server 錯誤代碼的英文說明。Server 訊息以繁體中文為主，中文介面照原文顯示。
 * 只收意義固定的代碼。invalid_request、conflict 等代碼有多種原因，維持原文以免誤導。
 */
const messages: Record<string, string> = {
  unauthorized: 'Sign-in is required or has expired.',
  forbidden: 'You do not have permission to do this.',
  not_found: 'Resource not found.',
  internal_error: 'The server could not complete the request.',
  users_unavailable: 'User data is unavailable right now.',
  session_capacity: 'Too many people are signed in. Try again later.',
  last_super_admin: 'At least one Super Admin is required.',
  stale_revision: 'The workspace admin data was updated. Reload to continue.',
  workspace_archiving: 'The workspace is being archived and is not accepting new work.',
  workspace_archived: 'The workspace is archived.',
  workspace_setup_incomplete: 'Finish the verification for each site first.',
  scope_confirmation_required: 'Confirm the workspace’s site scope first.',
  similar_test_decision_required: 'Choose whether to edit the existing script or continue with a new one.',
  author_off_topic: 'This conversation only covers Playwright tests, run results and test-related workspace settings. Describe the behavior you want to test.',
  author_clarification_required: 'Add the page to test, the actions or the expected results, or say which test question you want to clear up.',
  author_policy_unavailable: 'The check for test conversations is unavailable right now. Try again later.',
  gateway_unavailable: 'Agent Gateway cannot run this work right now.',
  continuation_budget_exhausted: 'This work cannot continue. It reached the total attempt limit, or the remaining model, tool or run time budget is too low. The saved draft and evidence are kept.',
  continuation_usage_unavailable: 'This task has no trusted budget or usage record, so it cannot continue safely. Review the saved draft and evidence first.',
  custom_report_not_configured: 'This version has no custom report. Turn off the custom report, then run it again.',
  custom_report_preview_stale: 'The draft or custom report settings changed. Create the preview again before using it.',
  custom_report_preview_incomplete: 'Make sure the trial run passed and all required evidence was saved.',
  corgi_reconciliation_required: 'The Corgi dispatch has not been reconciled. Contact an admin.',
};

export function serverMessage(code: unknown, message: string): string {
  return locale() === 'en' && typeof code === 'string' && Object.hasOwn(messages, code) ? messages[code] : message;
}
