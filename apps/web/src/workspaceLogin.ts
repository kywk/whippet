import { t } from './i18n';
import type { WorkspaceSiteAccountVerification, WorkspaceVerificationReason } from './types';

export const loginStateLabels: Record<WorkspaceSiteAccountVerification['state'], string> = {
  get pending() { return t('settings.notVerified'); }, get running() { return t('settings.validating'); }, get verified() { return t('settings.verified'); }, get failed() { return t('settings.verificationFailed'); },
};

export const loginVerificationReasons: Record<WorkspaceVerificationReason, string> = {
  get scope_confirmation_required() { return t('settings.confirmTheProposalScopeFirst'); },
  get login_setup_required() { return t('settings.inTheInterviewAddTheSign'); },
  get credentials_required() { return t('settings.saveThisAccountsCredentialsUnderSign'); },
  get unsupported_login_method() { return t('settings.onlyUsernameAndPasswordFormsAre'); },
  get login_rejected() { return t('settings.theSiteRejectedTheSignIn'); },
  get mfa_required() { return t('settings.theSiteRequiresMultiFactorAuthentication'); },
  get guest_accessible() { return t('settings.guestsAlsoMeetTheCurrentSuccess'); },
  get login_not_verified() { return t('settings.theSuccessConditionWasNotSeen'); },
  get credential_unavailable() { return t('settings.theSignInDetailsChangedOr'); },
  get invalid_evidence() { return t('settings.theServerCouldNotUseThis'); },
  get timed_out() { return t('settings.signInVerificationTimedOutMake'); },
  get cancelled() { return t('settings.signInVerificationCanceled'); },
  get interrupted() { return t('settings.signInVerificationWasInterruptedVerify'); },
};
