import { fallbackTranslator, type Translator } from "../lib/i18n";
const cloneMessages = (t: Translator = fallbackTranslator): Record<string, string> => ({
  conflict: t("chat.sessionRepositoryCloneErrors.thereIsAlreadyAnOngoingTaskFor"),
  invalid: t("chat.sessionRepositoryCloneErrors.theRepositoryAddressBranchOrDirectoryName"),
  existing: t("chat.sessionRepositoryCloneErrors.theTargetDirectoryAlreadyExistsPleaseChange"),
  authentication: t("chat.sessionRepositoryCloneErrors.repositoryAuthenticationFailedOrYouDoNot"),
  host_key: t("chat.sessionRepositoryCloneErrors.theSSHHostHasNotBeenTrusted"),
  network: t("chat.sessionRepositoryCloneErrors.unableToConnectToTheGitService"),
  timeout: t("chat.sessionRepositoryCloneErrors.cloningTimedOutPleaseCheckTheNetwork"),
  failed: t("chat.sessionRepositoryCloneErrors.cloningFailedPleaseCheckTheRepositoryAddress"),
  interrupted: t("chat.sessionRepositoryCloneErrors.cloningWasInterruptedAndTheCodeDirectory"),
  runtime_upgrade_required: t("chat.sessionRepositoryCloneErrors.theDevelopmentMachineNeedsToBeUpdated"),
});

export function cloneErrorMessage(code: string | undefined, fallback: string | undefined = undefined, t: Translator = fallbackTranslator): string {
  if (code === "chat.session_files_unavailable") return t("chat.sessionRepositoryCloneErrors.thePersonalDevelopmentMachineOrFileService");
  if (code === "chat.session_files_forbidden") return t("chat.sessionRepositoryCloneErrors.theCurrentAccountDoesNotHavePermission");
  if (code === "chat.session_files_not_found") return t("chat.sessionRepositoryCloneErrors.theSessionOrDirectoryDoesNotExist");
  if (code === "chat.session_files_not_supported") return t("chat.sessionRepositoryCloneErrors.thisSessionDoesNotSupportCloningRepositories");
  return code ? cloneMessages(t)[code.replace("chat.repository_clone_", "")] ?? (fallback ?? t("chat.sessionRepositoryCloneErrors.cloningFailedPleaseFillItInAgain")) : (fallback ?? t("chat.sessionRepositoryCloneErrors.cloningFailedPleaseFillItInAgain"));
}
