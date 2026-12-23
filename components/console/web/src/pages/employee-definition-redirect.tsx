import { Navigate, useLocation, useParams } from "react-router-dom";

/** 旧市场地址保留固定版本与来源参数，统一进入员工平台的同一详情。 */
export function EmployeeDefinitionRedirect() {
  const { workspaceId = "", assetId } = useParams();
  const { pathname, search } = useLocation();
  const target = pathname.endsWith("/new") ? "new" : encodeURIComponent(assetId ?? "");
  return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/my-ai/agents/${target}${search}`} />;
}
