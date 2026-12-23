import { createRoot } from "react-dom/client";
import { useState } from "react";
import { AgentToolActivity } from "../../src/components/agent-tool-activity";
function Probe() {
 const [loaded,setLoaded]=useState(false);
 return <main className="min-w-0 p-4"><div className={new URLSearchParams(location.search).has("narrow") ? "w-80 max-w-full" : "w-full"}>
 <AgentToolActivity title="持久工具结果" toolName="assistant_page_resource" callId="persisted-1" status="completed" input='{ "kind": "project" }' output={"long-output-".repeat(400)} durationMs={1234} truncated>
 <button onClick={()=>setLoaded(true)}>加载完整输出</button>{loaded && <p>完整输出分页已加载</p>}
 </AgentToolActivity></div></main>;
}
createRoot(document.getElementById("root")!).render(<Probe/>);
