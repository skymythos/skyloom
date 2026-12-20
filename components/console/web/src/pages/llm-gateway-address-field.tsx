import { Fragment } from "react";
import { PageFormField } from "../components/product/page";
import { Input } from "../components/ui/input";
import { useI18n } from "../components/use-i18n";

const protocolPaths = [
  { label: "onboarding.gateway.protocol.responses", path: "/responses" },
  { label: "onboarding.gateway.protocol.anthropicMessages", path: "/messages" },
  { label: "onboarding.gateway.protocol.chatCompletions", path: "/chat/completions" },
] as const;

function protocolBaseURL(value: string) {
  const trimmed = value.trim();
  if (!/^https?:\/\/[^/\s]/i.test(trimmed) || /[?#\\]/.test(trimmed)) return;
  try {
    const url = new URL(trimmed);
    if (url.username || url.password) return;
    const prefix = url.pathname.replace(/\/+$/, "");
    return url.origin + (prefix.endsWith("/v1") ? prefix : prefix + "/v1");
  } catch {
    return;
  }
}

type Props = {
  id: string;
  value: string;
  onValueChange: (value: string) => void;
  ariaLabel?: string;
  type?: "url";
  disabled?: boolean;
};

export function LLMGatewayAddressField({ id, value, onValueChange, ariaLabel, type, disabled }: Props) {
  const { t } = useI18n();
  const base = protocolBaseURL(value);
  const guideId = `${id}-guide`;
  return (
    <PageFormField
      htmlFor={id}
      label={t("settings.llmGatewaySettingsPage.gatewayUrl")}
      hint={<>
        <p id={guideId}>{t("settings.llmGatewaySettingsPage.gatewayBaseUrlHint")}</p>
        {base && <div className="mt-2 rounded-md bg-muted/40 px-3 py-2" data-slot="gateway-protocol-endpoints">
          <p className="mb-1">{t("settings.llmGatewaySettingsPage.gatewayEndpointPreview")}</p>
          <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-3 gap-y-1 text-foreground">
            {protocolPaths.map(({ label, path }) => <Fragment key={path}>
              <dt className="font-medium">{t(label)}</dt>
              <dd className="min-w-0 font-mono wrap-anywhere">{base}{path}</dd>
            </Fragment>)}
          </dl>
        </div>}
      </>}
    >
      <Input
        id={id}
        type={type}
        inputMode="url"
        aria-label={ariaLabel}
        aria-describedby={guideId}
        placeholder="https://gateway.example.com"
        value={value}
        disabled={disabled}
        onChange={(event) => onValueChange(event.target.value)}
      />
    </PageFormField>
  );
}
