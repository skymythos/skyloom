import { useEffect, useRef, useState, type RefObject } from "react";
import { Download, Shuffle } from "lucide-react";
import { Button } from "../../ui/button";
import { Dialog } from "../../ui/dialog";
import { ToggleGroup, ToggleGroupItem } from "../../ui/toggle-group";
import { useI18n } from "../../use-i18n";
import {
  EmployeeAvatarPresetView,
  employeeAvatarColorNames,
  employeeAvatarColorPalette,
  employeeAvatarMaterialNames,
  employeeAvatarShapeNames,
  formatEmployeeAvatarPreset,
  parseEmployeeAvatarPreset,
  randomEmployeeAvatar,
  type EmployeeAvatarColorName,
  type EmployeeAvatarMaterialName,
  type EmployeeAvatarPreset,
  type EmployeeAvatarVisualShape,
} from "../employee-avatar";
import { employeeBodySvgPath, employeeShapeEyeOffsetY } from "./geometry";
import type { EmployeeImAvatarBackground } from "./webgl";

const imBackgrounds: readonly EmployeeImAvatarBackground[] = ["tinted", "dark", "transparent"];

export function EmployeeImAvatarExportBar({
  preset,
  employeeName,
  disabled = false,
}: {
  preset: EmployeeAvatarPreset;
  employeeName?: string;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const [background, setBackground] = useState<EmployeeImAvatarBackground>("tinted");
  const circleRef = useRef<HTMLCanvasElement>(null);
  const roundedRef = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    let cancelled = false;
    void import("./webgl").then(({ renderEmployeeImIconToCanvas }) => {
      if (cancelled) return;
      if (circleRef.current) {
        renderEmployeeImIconToCanvas(circleRef.current, { preset, background, size: 88 });
      }
      if (roundedRef.current) {
        renderEmployeeImIconToCanvas(roundedRef.current, { preset, background, size: 88 });
      }
    });
    return () => {
      cancelled = true;
    };
  }, [preset, background]);

  const handleDownload = () => {
    void import("./webgl").then(({ downloadEmployeeImAvatarPng }) => {
      downloadEmployeeImAvatarPng({ preset, background, employeeName });
    });
  };

  return (
    <div className="grid gap-2.5 rounded-xl border border-border-soft bg-surface-subtle p-3" data-slot="employee-im-avatar-export">
      <div className="flex items-start justify-between gap-3">
        <div className="flex items-center gap-2.5 min-w-0">
          <div className="flex shrink-0 items-center gap-1.5">
            <canvas
              ref={circleRef}
              width={88}
              height={88}
              aria-label={t("employee.platform.imAvatar.circlePreview")}
              title={t("employee.platform.imAvatar.circlePreview")}
              className="size-9 rounded-full border border-border bg-background block"
            />
            <canvas
              ref={roundedRef}
              width={88}
              height={88}
              aria-label={t("employee.platform.imAvatar.roundedPreview")}
              title={t("employee.platform.imAvatar.roundedPreview")}
              className="size-9 rounded-lg border border-border bg-background block"
            />
          </div>
          <div className="min-w-0">
            <div className="text-xs font-semibold text-foreground">{t("employee.platform.imAvatar.title")}</div>
            <p className="mt-0.5 text-2xs text-muted-foreground">{t("employee.platform.imAvatar.description")}</p>
          </div>
        </div>
        <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={handleDownload}>
          <Download className="size-3.5" aria-hidden="true" />
          {t("employee.platform.imAvatar.download")}
        </Button>
      </div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-2xs text-muted-foreground">{t("employee.platform.imAvatar.bgLabel")}</span>
        <ToggleGroup
          type="single"
          variant="segmented"
          aria-label={t("employee.platform.imAvatar.bgLabel")}
          value={background}
          onValueChange={(next) => {
            if (next) setBackground(next as EmployeeImAvatarBackground);
          }}
        >
          {imBackgrounds.map((item) => (
            <ToggleGroupItem key={item} value={item} disabled={disabled} className="px-2.5">
              {t(`employee.platform.imAvatar.bg.${item}`)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>
    </div>
  );
}

function ShapeMiniThumb({
  shape,
  color,
}: {
  shape: EmployeeAvatarVisualShape;
  color: EmployeeAvatarColorName;
}) {
  const palette = employeeAvatarColorPalette[color];
  const eyeY = Math.round(employeeShapeEyeOffsetY(shape) * 100 - 16);
  return (
    <svg className="size-4 shrink-0 block overflow-visible" viewBox="-115 -115 230 230" aria-hidden="true">
      <path d={employeeBodySvgPath(shape)} fill={palette.hex} />
      <g fill={palette.eye}>
        <rect x={-30} y={eyeY} width={18} height={32} rx={9} />
        <rect x={12} y={eyeY} width={18} height={32} rx={9} />
      </g>
    </svg>
  );
}

export function EmployeeAvatarStudio({
  value,
  onChange,
  employeeName,
  disabled = false,
  showRandomButton = true,
}: {
  value: EmployeeAvatarPreset;
  onChange: (next: EmployeeAvatarPreset) => void;
  employeeName?: string;
  disabled?: boolean;
  showRandomButton?: boolean;
}) {
  const { t } = useI18n();
  const parsed = parseEmployeeAvatarPreset(value) ?? { shape: "cloud", color: "amber", material: "flat" };
  const isLegacyShape = !(employeeAvatarShapeNames as readonly string[]).includes(parsed.shape);
  const shapeChoices: readonly EmployeeAvatarVisualShape[] = isLegacyShape
    ? [...employeeAvatarShapeNames, parsed.shape]
    : employeeAvatarShapeNames;

  return (
    <div className="grid gap-3.5 min-w-0" data-slot="employee-avatar-studio">
      <div className="flex items-center justify-between gap-3 rounded-xl border border-border-soft bg-surface-subtle p-3">
        <div className="flex items-center gap-3 min-w-0">
          <EmployeeAvatarPresetView preset={value} size={80} interactive animated frameClassName="size-20" />
          <p className="text-xs leading-5 text-muted-foreground">{t("employee.platform.avatarInteractHint")}</p>
        </div>
        {showRandomButton && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="shrink-0"
            disabled={disabled}
            onClick={() => onChange(randomEmployeeAvatar(value))}
          >
            <Shuffle className="size-3.5" aria-hidden="true" />
            {t("employee.platform.randomAvatar")}
          </Button>
        )}
      </div>

      <div className="grid gap-1.5">
        <span className="text-xs font-medium text-foreground">{t("employee.platform.avatarMaterial")}</span>
        <ToggleGroup
          type="single"
          variant="segmented"
          className="justify-self-start"
          aria-label={t("employee.platform.avatarMaterial")}
          value={parsed.material}
          onValueChange={(next) => {
            if (next) onChange(formatEmployeeAvatarPreset(parsed.shape, parsed.color, next as EmployeeAvatarMaterialName));
          }}
        >
          {employeeAvatarMaterialNames.map((mat) => (
            <ToggleGroupItem key={mat} value={mat} disabled={disabled}>
              {t(`employee.platform.material.${mat}`)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>

      <div className="grid gap-1.5">
        <span className="text-xs font-medium text-foreground">{t("employee.platform.avatarShape")}</span>
        <ToggleGroup
          type="single"
          variant="outline"
          aria-label={t("employee.platform.avatarShape")}
          value={parsed.shape}
          onValueChange={(next) => {
            if (next) onChange(formatEmployeeAvatarPreset(next as EmployeeAvatarVisualShape, parsed.color, parsed.material));
          }}
        >
          {shapeChoices.map((shape) => (
            <ToggleGroupItem key={shape} value={shape} disabled={disabled} className="px-2.5">
              <ShapeMiniThumb shape={shape} color={parsed.color} />
              {t(`employee.platform.shape.${shape}`)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>

      <div className="grid gap-1.5">
        <span className="text-xs font-medium text-foreground">{t("employee.platform.avatarColor")}</span>
        <ToggleGroup
          type="single"
          variant="outline"
          aria-label={t("employee.platform.avatarColor")}
          value={parsed.color}
          onValueChange={(next) => {
            if (next) onChange(formatEmployeeAvatarPreset(parsed.shape, next as EmployeeAvatarColorName, parsed.material));
          }}
        >
          {employeeAvatarColorNames.map((color) => (
            <ToggleGroupItem key={color} value={color} disabled={disabled} className="px-2.5">
              <svg className="size-3.5 shrink-0 block" viewBox="0 0 16 16" aria-hidden="true">
                <circle cx={8} cy={8} r={6.5} fill={employeeAvatarColorPalette[color].hex} />
              </svg>
              {t(`employee.platform.color.${color}`)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>

      <EmployeeImAvatarExportBar preset={value} employeeName={employeeName} disabled={disabled} />
    </div>
  );
}

export function EmployeeImAvatarDialog({
  open,
  onClose,
  preset,
  employeeName,
  fallbackFocusRef,
}: {
  open: boolean;
  onClose: () => void;
  preset: EmployeeAvatarPreset;
  employeeName?: string;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
}) {
  const { t } = useI18n();
  return (
    <Dialog
      open={open}
      onClose={onClose}
      fallbackFocusRef={fallbackFocusRef}
      title={t("employee.platform.imAvatar.menu")}
      footer={
        <Button type="button" variant="outline" onClick={onClose}>
          {t("employee.platform.imAvatar.close")}
        </Button>
      }
    >
      <div className="grid gap-3.5">
        <div className="flex items-center gap-3 rounded-xl border border-border-soft bg-surface-subtle p-3">
          <EmployeeAvatarPresetView preset={preset} size={72} interactive animated frameClassName="size-18" />
          <p className="text-xs leading-5 text-muted-foreground">{t("employee.platform.avatarInteractHint")}</p>
        </div>
        <EmployeeImAvatarExportBar preset={preset} employeeName={employeeName} />
      </div>
    </Dialog>
  );
}
