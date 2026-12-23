import { ProductShell } from "./product-shell";

/** 账户页面复用产品框架，Workspace 仅提供导航上下文。 */
export function AccountShell() {
  return <ProductShell personal />;
}
