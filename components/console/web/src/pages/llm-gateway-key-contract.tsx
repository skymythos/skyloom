import { Streamdown, type Components } from "streamdown";
import { Table } from "../components/ui/table";
import contractText from "../../docs/llm-gateway-key-management.md?raw";
import contractSpecURL from "../../docs/llm-gateway-key-management.openapi.yaml?url";

const specFileName = "llm-gateway-key-management.openapi.yaml";
const contractMarkdown = contractText.replace(`(${specFileName})`, `(${contractSpecURL})`);

const components: Components = {
  h1: ({ children }) => <h3 className="mb-4 text-xl font-semibold leading-snug">{children}</h3>,
  h2: ({ children }) => <h4 className="mt-7 mb-3 text-base font-semibold">{children}</h4>,
  p: ({ children }) => <p className="mb-3">{children}</p>,
  table: ({ children }) => <Table stickyColumns="none" containerClassName="mb-4 max-w-full rounded-lg border border-border" className="w-full min-w-160 table-fixed text-left">
      <colgroup><col className="w-1/4" /><col /><col /></colgroup>
      {children}
    </Table>,
  th: ({ children }) => <th scope="col" className="bg-muted px-3 py-2 font-medium">{children}</th>,
  td: ({ children }) => <td className="border-t border-border px-3 py-3 align-top">{children}</td>,
  code: ({ children }) => <code className="wrap-anywhere rounded bg-muted px-1 font-mono text-xs">{children}</code>,
  a: ({ href, children }) => {
    const className = "text-primary underline underline-offset-4";
    if (href === contractSpecURL) {
      return <a className={className} href={contractSpecURL} download={specFileName}>{children}</a>;
    }
    // 仓库内部文档路径在 Console 部署中无法解析，保留引用名称。
    if (!href || !/^https?:\/\//.test(href)) return <span>{children}</span>;
    return <a className={className} href={href} target="_blank" rel="noreferrer">{children}</a>;
  },
};

export default function GatewayKeyContract() {
  return <Streamdown mode="static" skipHtml controls={false} components={components} className="wrap-anywhere text-sm leading-6">
    {contractMarkdown}
  </Streamdown>;
}
