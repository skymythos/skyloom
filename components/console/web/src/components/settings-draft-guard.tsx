import { useI18n } from "./use-i18n";
import { useSettingsDraftNavigation } from "./settings-draft-navigation";
import { useEffect, useState } from "react";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";

/** 关闭编辑器前保护内存草稿；不把凭据保存到浏览器存储。成功保存应直接关闭。 */
export function useSettingsDraftGuard(dirty: boolean, pending: boolean, close: () => void) { const { t } = useI18n();
  useSettingsDraftNavigation(dirty, pending);
  const [confirm, setConfirm] = useState(false);
  useEffect(() => {
    if (!dirty) return;
    const prevent = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener("beforeunload", prevent);
    return () => window.removeEventListener("beforeunload", prevent);
  }, [dirty]);
  return {
    requestClose: () => { if (pending) return; if (dirty) setConfirm(true); else close(); },
    confirmation: <Dialog open={confirm} layer="nested" title={t("settings.settingsDraftGuard.discardUnsavedChanges")} onClose={() => setConfirm(false)} footer={<><Button variant="outline" onClick={() => setConfirm(false)}>{t("settings.settingsDraftGuard.continueEditing")}</Button><Button onClick={() => { setConfirm(false); close(); }}>{t("settings.settingsDraftGuard.discardChanges")}</Button></>}><p className="text-sm leading-6 text-muted-foreground">{t("settings.settingsDraftGuard.savedConfigurationWillRemainUnsavedInputWillBeCleared")}</p></Dialog>,
  };
}
