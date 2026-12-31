import { t } from './i18n';

// 檢查結果與不可委派原因的繁體中文說明；代碼來自 server，不顯示原始錯誤。
export const REASON_TEXT: Record<string, string> = {
  get instance_unavailable() { return t('agents.theInstanceWasRevokedOrIs'); },
  get policy_missing() { return t('agents.noRunPolicySet'); },
  get stage_not_delegated() { return t('agents.thisStageIsNotAuthorizedFor'); },
  get capability_missing() { return t('agents.theInstanceDidNotReportChromium'); },
  get environment_unknown() { return t('agents.theInstanceHasNotReportedIts'); },
  get probe_missing() { return t('agents.theEnvironmentCheckHasNotBeen'); },
  get probe_failed() { return t('agents.theLatestEnvironmentCheckFailed'); },
  get probe_scope_changed() { return t('agents.theDirectoryOrSiteScopeChanged'); },
  get environment_drift() { return t('agents.theInstancesEnvironmentVersionOrToolchain'); },
  get probe_expired() { return t('agents.theCheckResultExpiredCheckAgain'); },
  get browser_unavailable() { return t('agents.chromiumCouldNotStart'); }, get chromium_not_installed() { return t('agents.chromiumIsNotInstalledOnThe'); }, get chromium_launch_failed() { return t('agents.chromiumFailedToStart'); }, get playwright_missing() { return t('agents.playwrightIsMissingOnTheHost'); },
  get browser_not_closed() { return t('agents.theBrowserDidNotCloseProperly'); },
  get root_not_registered() { return t('agents.thisRootDirectoryIsNotRegistered'); },
  get path_escapes_root() { return t('agents.thePathOrALinkLeaves'); },
  get directory_not_readable() { return t('agents.theDirectoryDoesNotExistOr'); }, get directory_not_writable() { return t('agents.theDirectoryIsNotWritable'); }, get isolated_dir_unavailable() { return t('agents.theIsolatedDirectoryCouldNotBe'); },
  get write_attempted_on_read_only() { return t('agents.theInstanceTriedToWriteTo'); },
  get test_file_not_removed() { return t('agents.theTestFileWasNotCleaned'); },
  get redirected_out_of_origin() { return t('agents.redirectedToASiteOutsideThe'); },
  get page_marker_missing() { return t('agents.thePageIsMissingTheExpected'); }, get unexpected_status() { return t('agents.theSiteDidNotReturnA'); },
  get site_not_checked() { return t('agents.noCheckResultForThisSite'); }, get unapproved_origin_visited() { return t('agents.theInstanceOpenedASiteThat'); },
  get navigation_failed() { return t('agents.couldNotConnectToTheSite'); }, get invalid_site() { return t('agents.invalidSiteSettings'); }, get site_probe_failed() { return t('agents.siteCheckFailed'); },
};
export const CHECK_TEXT: Record<string, string> = {
  get browser() { return t('agents.browserStart'); }, get browser_closed() { return t('agents.browserClose'); }, get directory_root() { return t('agents.rootDirectoryRegistration'); }, get directory_scope() { return t('agents.pathScope'); }, get directory_read() { return t('agents.directoryRead'); },
  get directory_write() { return t('agents.directoryWrite'); }, get directory_clean() { return t('agents.testFileCleanup'); }, get site() { return t('agents.site'); },
};
export const reasonText = (code?: string) => (code && REASON_TEXT[code]) || (code ? t('agents.failed', { code }) : '');

export const CREDENTIAL_REASON_TEXT: Record<string, string> = {
  get recipient_mismatch() { return t('agents.theRecipientDoesNotMatchThe'); }, get mode_not_deliverable() { return t('agents.thisAccountUsesManagedSignIn'); }, get disclosure_missing() { return t('agents.directDisclosureHasNotBeenApproved'); },
  get account_not_delegated() { return t('agents.theAccountOrSiteIsOutside'); }, get account_not_in_task() { return t('agents.theAccountIsNotAuthorizedFor'); }, get approver_revoked() { return t('agents.theApproverNoLongerHasPermission'); },
  get login_origin_not_approved() { return t('agents.theSignInPageIsNot'); }, get credential_unavailable() { return t('agents.noValidSuccessfulSignInYet'); }, get credential_changed() { return t('agents.theCredentialOrSettingsVersionChanged'); },
  get grant_used() { return t('agents.theHandoverPermitWasAlreadyUsed'); }, get grant_expired() { return t('agents.theHandoverPermitExpired'); }, get grant_mismatch() { return t('agents.theHandoverPermitDoesNotMatch'); }, get grant_unknown() { return t('agents.theHandoverPermitDoesNotExist'); },
  get delivery_limit() { return t('agents.theHandoverLimitForThisAttempt'); }, get not_delegated() { return t('agents.thisTaskIsNotDelegated'); }, get stage_not_delegated() { return t('agents.thisStageIsNotDelegated'); }, get policy_missing() { return t('agents.noRunPolicyYet'); },
  get lease_stale() { return t('agents.theLeaseIsNoLongerValid'); }, get grant_revoked() { return t('agents.authorizationWasRevoked'); },
};
export const CREDENTIAL_OUTCOME_TEXT = { get issued() { return t('agents.permitIssued'); }, get delivered() { return t('agents.handedOver'); }, get denied() { return t('agents.denied2'); } } as const;
