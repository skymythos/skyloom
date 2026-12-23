import { forwardRef } from "react";
import { LoaderCircle } from "lucide-react";
import { useI18n } from "../use-i18n";
import { Button, type ButtonProps } from "./button";

export type SaveButtonProps = Omit<ButtonProps, "asChild"> & {
  pending: boolean;
  pendingLabel?: string;
};

/** 配置保存共用等待状态；结果反馈由 useSettingsMutation 处理。 */
export const SaveButton = forwardRef<HTMLButtonElement, SaveButtonProps>(({ pending, pendingLabel, disabled, children, type = "submit", ...props }, ref) => {
  const { t } = useI18n();
  return <Button {...props} ref={ref} type={type} disabled={disabled || pending} aria-busy={pending}>
    {pending && <LoaderCircle aria-hidden="true" className="motion-safe:animate-spin" />}
    {pending ? pendingLabel ?? t("common.saving") : children ?? t("common.save")}
  </Button>;
});
SaveButton.displayName = "SaveButton";
