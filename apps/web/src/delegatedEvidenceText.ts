import { t } from './i18n';

// 證據採認與發佈阻擋原因的繁體中文說明；代碼來自 server。
export const EVIDENCE_STATUS: Record<string, string> = {
  get accepted() { return t('review.accepted'); }, get failed() { return t('common.validationFailed'); }, get rejected() { return t('review.rejected'); }, get stale() { return t('review.noLongerValid2'); }, get requires_recheck() { return t('review.waitingForManagedReCheck'); },
};
export const EVIDENCE_REASON: Record<string, string> = {
  get tests_failed() { return t('review.testFailedFailureReportSaved'); },
  get managed_recheck_required() { return t('review.thisWorkspaceRequiresAManagedRe'); },
  get not_independently_comparable() { return t('review.whippetCannotCompareThisScriptsTest'); },
  get malformed() { return t('review.theEvidenceHasAnInvalidFormat'); }, get stage_mismatch() { return t('review.theStageDoesNotMatch'); }, get identity_mismatch() { return t('review.theWorkInstanceOrWorkspaceDoes'); },
  get challenge_mismatch() { return t('review.theValidationIdDoesNotMatch'); }, get nonce_replayed() { return t('review.aValidationIdThatWasAlready'); },
  get version_mismatch() { return t('review.theRevisionOrScriptDigestDoes'); }, get revision_superseded() { return t('review.theDraftHasANewerRevision'); },
  get scope_or_policy_changed() { return t('review.theSiteScopeOrRunPolicy'); }, get environment_changed() { return t('review.theInstancesEnvironmentChanged'); },
  get runtime_missing() { return t('review.theBrowserOrPlaywrightVersionIs'); }, get time_invalid() { return t('review.theStartAndEndTimesAre'); },
  get empty_tests() { return t('review.theTestSetIsEmpty'); }, get test_missing() { return t('review.requiredTestsAreMissing'); }, get unexpected_test() { return t('review.unexpectedTestsWereFound'); },
  get assertion_missing() { return t('review.requiredAssertionsAreMissing'); }, get assertion_skipped() { return t('review.requiredAssertionsWereSkipped'); }, get assertion_invalid() { return t('review.theAssertionRecordIsInvalid'); },
  get duplicate_test() { return t('review.duplicateTests'); }, get test_id_invalid() { return t('review.invalidTestCode'); }, get status_invalid() { return t('review.invalidStatus'); }, get status_inconsistent() { return t('review.theSummaryDoesNotMatchThe'); },
  get report_missing() { return t('review.theReportAttachmentIsMissing'); }, get report_unreadable() { return t('review.theReportAttachmentCannotBeRead'); }, get report_mismatch() { return t('review.theReportContentDoesNotMatch'); },
  get artifact_missing() { return t('review.aDeclaredAttachmentWasNotDelivered'); }, get artifact_hash_mismatch() { return t('review.theAttachmentsDigestOrSizeDoes'); }, get artifact_undeclared() { return t('review.anUndeclaredAttachmentWasReceived'); }, get artifact_invalid() { return t('review.theAttachmentDeclarationIsInvalid'); },
};
export const BLOCKED_REASON: Record<string, string> = {
  get evidence_missing() { return t('review.noFormalEvidenceReceivedYet'); }, get evidence_not_accepted() { return t('review.theEvidenceWasNotAccepted'); }, get evidence_invalidated() { return t('review.theEvidenceIsNoLongerValid'); },
  get revision_mismatch() { return t('review.theEvidenceIsForADifferent'); }, get bundle_mismatch() { return t('review.theEvidenceIsForADifferent2'); },
  get scope_or_policy_changed() { return t('review.theSiteScopeAccountOrRun'); }, get instance_unauthorized() { return t('review.theInstanceWasRevokedOrIs'); },
  get recheck_pending() { return t('review.theManagedReCheckIsNot'); }, get recheck_failed() { return t('review.theManagedReCheckFailedOr'); },
};
