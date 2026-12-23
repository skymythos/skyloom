import type { Dispatch, SetStateAction } from "react";
import { PageFormField } from "../../components/product/page";
import { ResourceAudit } from "../../components/resource-audit";
import { Button } from "../../components/ui/button";
import { Dialog } from "../../components/ui/dialog";
import { Input } from "../../components/ui/input";
import { TabsContent } from "../../components/ui/tabs";
import { useI18n } from "../../components/use-i18n";
import { DocumentCreateDialog, GrantList } from "../../components/knowledge-workspace-controls";
import { useCurrentIdentity } from "../../lib/auth-api";
import { knowledgeDate, knowledgeError } from "../../lib/knowledge-navigation";
import { useWorkspaceActorResolver } from "../../lib/workflow-resource-display";
import type { ManagedKnowledgeBase, KnowledgeGrant } from "../../lib/types";
import type { KnowledgeFolderAction } from "./knowledge-documents-tab";

interface KnowledgeSettingsTabProps {
  base: ManagedKnowledgeBase;
  grants: KnowledgeGrant[];
  canDelete: boolean;
  canManage: boolean;
  grantWorkspace: string;
  grantPending: boolean;
  grantError: unknown;
  onChangeGrantWorkspace: (value: string) => void;
  onSubmitGrant: () => void;
  onOpenArchive: () => void;
  onSelectRevoke: (id: string) => void;
}

export function KnowledgeSettingsTab({
  base,
  grants,
  canDelete,
  canManage,
  grantWorkspace,
  grantPending,
  grantError,
  onChangeGrantWorkspace,
  onSubmitGrant,
  onOpenArchive,
  onSelectRevoke,
}: KnowledgeSettingsTabProps) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const resolveActor = useWorkspaceActorResolver(base.ownerWorkspaceId, identity.data);

  return (
    <TabsContent value="settings" className="py-6">
      <div className="grid gap-8 @3xl:grid-cols-2">
        <section>
          <h2 className="text-sm font-semibold">{t("knowledge.knowledgeBasePage.basicInformation")}</h2>
          <dl className="mt-5 grid grid-cols-[6rem_minmax(0,1fr)] gap-4 text-xs">
            <dt>{t("knowledge.knowledgeBasePage.knowledgeBaseID")}</dt>
            <dd className="break-all">{base.id}</dd>
            <dt>{t("knowledge.knowledgeBasePage.belongToWorkspace")}</dt>
            <dd className="break-all">{base.ownerWorkspaceId}</dd>
            <dt>{t("knowledge.knowledgeBasePage.updateTime")}</dt>
            <dd>{knowledgeDate(base.updatedAt, t)}</dd>
          </dl>
          <ResourceAudit hideUpdatedAt createdBy={resolveActor(base.createdBy)} createdAt={base.createdAt} updatedBy={resolveActor(base.updatedBy)} />
          <p className="mt-5 text-xs leading-6 text-muted-foreground">
            {t("knowledge.knowledgeBasePage.catalogsInheritKnowledgeBaseAccessRightsThe")}
          </p>
          {canDelete && (
            <Button className="mt-5" variant="outline" onClick={onOpenArchive}>
              {t("knowledge.knowledgeBasePage.archiveKnowledgeBase")}
            </Button>
          )}
        </section>
        <section>
          <h2 className="text-sm font-semibold">{t("knowledge.knowledgeBasePage.accessRights")}</h2>
          <p className="mt-2 text-xs leading-6 text-muted-foreground">
            {t("knowledge.knowledgeBasePage.sharingMembersCanOnlyReadAuthorizedPublished")}
          </p>
          {canManage && (
            <form
              className="my-4 flex flex-wrap gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                if (grantWorkspace.trim() && !grantPending) onSubmitGrant();
              }}
            >
              <Input
                aria-label={t("knowledge.knowledgeBasePage.authorizeWorkspaceID")}
                className="w-64"
                value={grantWorkspace}
                onChange={(e) => onChangeGrantWorkspace(e.target.value)}
              />
              <Button disabled={!grantWorkspace.trim() || grantPending}>
                {t("knowledge.knowledgeBasePage.addReadOnlyAuthorization")}
              </Button>
            </form>
          )}
          {Boolean(grantError) && (
            <p role="alert" className="mb-3 text-xs text-destructive">
              {knowledgeError(grantError, t)}
            </p>
          )}
          <GrantList grants={grants} canManage={canManage} onRevoke={onSelectRevoke} />
        </section>
      </div>
    </TabsContent>
  );
}

interface KnowledgeBaseDialogsProps {
  baseName: string;
  createTarget: string | null;
  name: string;
  newContent: string;
  createPending: boolean;
  createError: unknown;
  onChangeName: (value: string) => void;
  onChangeContent: (value: string) => void;
  onSubmitCreate: () => void;
  onCloseCreate: () => void;
  folderAction: KnowledgeFolderAction | null;
  folderPending: boolean;
  folderError: unknown;
  onChangeFolderAction: Dispatch<SetStateAction<KnowledgeFolderAction | null>>;
  onSubmitFolderAction: () => void;
  revokeID: string | null;
  revokePending: boolean;
  revokeError: unknown;
  onCloseRevoke: () => void;
  onConfirmRevoke: () => void;
  archiveOpen: boolean;
  archivePending: boolean;
  archiveError: unknown;
  onCloseArchive: () => void;
  onConfirmArchive: () => void;
}

export function KnowledgeBaseDialogs({
  baseName,
  createTarget,
  name,
  newContent,
  createPending,
  createError,
  onChangeName,
  onChangeContent,
  onSubmitCreate,
  onCloseCreate,
  folderAction,
  folderPending,
  folderError,
  onChangeFolderAction,
  onSubmitFolderAction,
  revokeID,
  revokePending,
  revokeError,
  onCloseRevoke,
  onConfirmRevoke,
  archiveOpen,
  archivePending,
  archiveError,
  onCloseArchive,
  onConfirmArchive,
}: KnowledgeBaseDialogsProps) {
  const { t } = useI18n();

  return (
    <>
      <DocumentCreateDialog
        open={createTarget !== null}
        targetPath={createTarget ?? ""}
        name={name}
        content={newContent}
        onContent={onChangeContent}
        pending={createPending}
        error={createError}
        onName={onChangeName}
        onSubmit={onSubmitCreate}
        onClose={() => {
          if (!createPending) onCloseCreate();
        }}
      />
      <Dialog
        open={Boolean(folderAction)}
        tone={folderAction?.kind === "archive" ? "danger" : "default"}
        title={
          folderAction?.kind === "archive"
            ? t("knowledge.knowledgeBasePage.archiveDirectory")
            : folderAction?.kind === "move"
              ? t("knowledge.knowledgeBasePage.moveOrRenameDirectory")
              : t("knowledge.knowledgeBasePage.createNewDirectory")
        }
        busy={folderPending}
        closeDisabled={folderPending}
        onClose={() => onChangeFolderAction(null)}
        footer={
          <>
            <Button
              variant="outline"
              data-dialog-cancel={folderAction?.kind === "archive" ? "" : undefined}
              disabled={folderPending}
              onClick={() => onChangeFolderAction(null)}
            >
              {t("knowledge.knowledgeBasePage.cancel")}
            </Button>
            <Button
              variant={folderAction?.kind === "archive" ? "destructive" : "default"}
              disabled={!folderAction?.path.trim() || folderPending}
              onClick={onSubmitFolderAction}
            >
              {t("knowledge.knowledgeBasePage.confirm")}
            </Button>
          </>
        }
      >
        {folderAction?.kind === "archive" ? (
          <p className="text-sm leading-6 text-muted-foreground">
            {t("knowledge.knowledgeBasePage.theContentsOfTheArchiveDirectoryAnd", { value1: folderAction.path })}
          </p>
        ) : (
          <PageFormField label={t("knowledge.knowledgeBasePage.directoryPath")}>
            <Input
              aria-label={t("knowledge.knowledgeBasePage.directoryPath")}
              value={folderAction?.path ?? ""}
              onChange={(e) => onChangeFolderAction((value) => (value ? { ...value, path: e.target.value } : null))}
            />
          </PageFormField>
        )}
        {Boolean(folderError) && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {knowledgeError(folderError, t)}
          </p>
        )}
      </Dialog>
      <Dialog
        open={Boolean(revokeID)}
        tone="danger"
        title={t("knowledge.knowledgeBasePage.revokeReadOnlyAuthorization")}
        busy={revokePending}
        closeDisabled={revokePending}
        onClose={onCloseRevoke}
        footer={
          <>
            <Button variant="outline" data-dialog-cancel="" disabled={revokePending} onClick={onCloseRevoke}>
              {t("knowledge.knowledgeBasePage.cancel")}
            </Button>
            <Button variant="destructive" disabled={revokePending} onClick={onConfirmRevoke}>
              {t("knowledge.knowledgeBasePage.revokeAuthorization")}
            </Button>
          </>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t("knowledge.knowledgeBasePage.theTargetWorkspaceWillNoLongerBe")}
        </p>
        {Boolean(revokeError) && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {knowledgeError(revokeError, t)}
          </p>
        )}
      </Dialog>
      <Dialog
        open={archiveOpen}
        tone="danger"
        title={t("knowledge.knowledgeBasePage.archiveKnowledgeBase")}
        busy={archivePending}
        closeDisabled={archivePending}
        onClose={onCloseArchive}
        footer={
          <>
            <Button variant="outline" data-dialog-cancel="" disabled={archivePending} onClick={onCloseArchive}>
              {t("knowledge.knowledgeBasePage.cancel")}
            </Button>
            <Button variant="destructive" disabled={archivePending} onClick={onConfirmArchive}>
              {t("knowledge.knowledgeBasePage.confirmArchiving")}
            </Button>
          </>
        }
      >
        <p className="text-sm leading-6 text-muted-foreground">
          {t("knowledge.knowledgeBasePage.afterArchivingRetrievalIsStoppedAndExisting", { value1: baseName })}
        </p>
        {Boolean(archiveError) && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {knowledgeError(archiveError, t)}
          </p>
        )}
      </Dialog>
    </>
  );
}
