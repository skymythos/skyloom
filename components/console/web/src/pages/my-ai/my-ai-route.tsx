import { useI18n } from "../../components/use-i18n";
import {
  Navigate,
  useLocation,
  useNavigate,
  useParams,
  useSearchParams,
} from "react-router-dom";
import { useCurrentIdentity } from "../../lib/auth-api";
import { colleagueApi } from "../../lib/colleague-api";
import { MyAiPage } from "./my-ai-page";
import { MyAiPageFrame as PageFrame, PageState } from "../../components/product/page";
export function MyAiRoute() {
  const { t } = useI18n();
  const { workspaceId = "" } = useParams();
  const navigate = useNavigate();
  const identity = useCurrentIdentity();
  if (identity.isPending)
    return <PageFrame><PageState kind="loading" title={t("chat.myAiRoute.confirmingMyIdentity")} /></PageFrame>;
  if (identity.isError) return <Navigate replace to="/login" />;
  return (
    <MyAiPage
      ownerId={identity.data.userId}
      workspaceId={workspaceId}
      api={colleagueApi}
      onStartCollaboration={(employee) => {
        const meta = employee as { id: string; kind?: string; name?: string };
        const q = meta.kind === "specialist"
          ? new URLSearchParams({
              mode: "agent",
              directEmployeeId: meta.id,
              ...(meta.name ? { directEmployeeName: meta.name } : {}),
            })
          : new URLSearchParams({
              mode: "agent",
              employeeId: meta.id,
            });
        navigate(`/w/${encodeURIComponent(workspaceId)}/chat?${q}`);
      }}
    />
  );
}
export function LegacyAboutMeRedirect() {
  const { t } = useI18n();
  const [params] = useSearchParams();
  const location = useLocation();
  const identity = useCurrentIdentity();
  const { workspaceId } = useParams();
  if (identity.isPending)
    return <PageFrame><PageState kind="loading" title={t("chat.myAiRoute.loadingAccountNumber")} /></PageFrame>;
  if (identity.isError) return <Navigate replace to="/login" />;
  const target =
    workspaceId ?? identity.data.workspaceMemberships?.[0]?.workspaceId;
  if (!target)
    return <PageFrame><PageState kind="error" title={t("chat.myAiRoute.thereIsNoWorkspaceAccessibleToThe")} /></PageFrame>;
  const next = new URLSearchParams(params);
  next.set("section", "skybot");
  const fallback = location.pathname.endsWith("/my-memory") || params.has("memoryId") || params.has("memorySource") ? "memory" : "about";
  const requested = params.get("tab");
  const explicitTab = requested && ["about", "memory", "records", "recalls"].includes(requested) ? requested : undefined;
  next.set("tab", explicitTab ?? fallback);
  return (
    <Navigate
      replace
      to={`/w/${encodeURIComponent(target)}/my-ai?${next}`}
    />
  );
}
