import { useI18n } from "./use-i18n";
import { X } from "lucide-react";
import { useState } from "react";
import { CreateTaskPage, type CreateTaskInitialDraft } from "../pages/create-task-page";
import { useConsolePreferences } from "./console-preferences";
import { Button } from "./ui/button";
import { Drawer, DrawerContent, DrawerTitle } from "./ui/drawer";

export function CreateTaskDrawer({ initialDraft, onClose, onCreated }: { initialDraft?: CreateTaskInitialDraft; onClose: () => void; onCreated: (taskId: string) => void }) {
  const { t } = useI18n();
  const { language } = useConsolePreferences();
  const en = language === "en";
  const rebuilding = Boolean(initialDraft?.sourceTaskId);
  const [pending, setPending] = useState(false);

  return (
    <Drawer open onOpenChange={(open) => { if (!open && !pending) onClose(); }}>
      <DrawerContent data-slot="create-task-drawer" data-mode={rebuilding ? "rebuild" : "create"} aria-busy={pending || undefined} className="flex flex-col w-[min(45rem,100%)]" onEscapeKeyDown={(event) => { if (pending) event.preventDefault(); }} onPointerDownOutside={(event) => { if (pending) event.preventDefault(); }}>
        <header data-slot="create-task-drawer-header" className="flex min-h-15 shrink-0 items-center justify-between gap-6 border-b border-border-soft px-4 pl-6">
          <DrawerTitle className="text-base font-semibold">{rebuilding ? (t("task.createTaskDrawer.rebuildTask")) : (t("task.createTaskDrawer.createTask"))}</DrawerTitle>
          <Button variant="ghost" size="icon" type="button" aria-label={rebuilding ? (t("task.createTaskDrawer.closeRebuildTaskDrawer")) : (t("task.createTaskDrawer.closeCreateTaskDrawer"))} disabled={pending} onClick={onClose}><X size={18} /></Button>
        </header>
        <CreateTaskPage mode="drawer" initialDraft={initialDraft} onCancel={onClose} onCreated={onCreated} onPendingChange={setPending} />
      </DrawerContent>
    </Drawer>
  );
}
