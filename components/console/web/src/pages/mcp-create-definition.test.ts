import { expect, it } from "vitest";
import { definitionIssue, initialLocalMCP, prepareMCPDefinition, previewSource, queryTemplatesIssue, rowIssue } from "./mcp-create-definition";
import { mcpSourceIssue, openAPIDocumentIssue } from "./mcp-source-validation";
it("本地静态校验可执行文件、argv与env引用，拒绝互斥来源字段", () => {
  expect(definitionIssue({...initialLocalMCP(),args:["package"]},[],[],"")).toBe("");
  for(const command of ["", "npx -y", "python\nserver.py"]) expect(mcpSourceIssue({...initialLocalMCP(),command})).toMatchObject({messageKey:"mcp.gateway.invalidCommand"});
  expect(mcpSourceIssue({...initialLocalMCP(),args:[]})).toBeTruthy();
  expect(mcpSourceIssue({...initialLocalMCP(),command:"python",args:[]})).toBe("");
  for(const patch of [{url:"https://example.test"},{document:"openapi: 3.1.0"},{documentUrl:"https://example.test"},{transport:"sse" as const},{auth:{type:"oauth" as const}},{headers:{Header:"value"}}]) expect(mcpSourceIssue({...initialLocalMCP(),args:["package"],...patch})).toMatchObject({messageKey:"mcp.gateway.invalidSource"});
  expect(mcpSourceIssue({...initialLocalMCP(),args:["one\ntwo"]})).toBeTruthy();
  expect(mcpSourceIssue({...initialLocalMCP(),env:{"Bad Key":"{{artifact.TOKEN}}"}})).toBeTruthy();
  expect(mcpSourceIssue({...initialLocalMCP(),env:{TOKEN:"literal"}})).toBeTruthy();
});
it("多行Header/env验证名称、重复、CRLF、大小与完整引用", () => {
  for(const rows of [[{id:"1",name:"Bad Key",value:"value"}],[{id:"1",name:"X",value:""}],[{id:"1",name:"X",value:"one\ntwo"}],[{id:"1",name:"X",value:"x".repeat(8193)}],[{id:"1",name:"X",value:"1"},{id:"2",name:"x",value:"2"}]]) expect(rowIssue(rows)).toBeTruthy();
  expect(rowIssue([{id:"1",name:"TOKEN",value:"literal"}],true)).toBeTruthy();
  expect(rowIssue([{id:"1",name:"TOKEN",value:"{{artifact.TOKEN}}"}],true)).toBe("");
  expect(definitionIssue({url:"https://example.test",auth:{type:"header"}},[],[],"")).toBeTruthy();
  expect(definitionIssue({url:"https://example.test",auth:{type:"oauth",oauth:{}}},[],[],"secret")).toBeTruthy();
  for(const url of ["", "bad-url", "ftp://example.test", "https://user:pass@example.test", "https://example.test/#fragment", "https://{{artifact.HOST}}/"]) expect(definitionIssue({url},[],[],"")).toBeTruthy();
});
it("OpenAPI要求独立基础地址与3.0/3.1文档；文档上传校验不依赖基础地址", () => {
  expect(mcpSourceIssue({type:"openapi",url:"",document:"openapi: 3.1.0"})).toMatchObject({messageKey:"mcp.gateway.baseRequired"});
  for(const document of ["openapi: 3.0.3",'{"openapi":"3.1.0"}']) expect(openAPIDocumentIssue(document)).toBe("");
  for(const document of ["openapi: [", "null", "openapi: 2.0", "openapi: 3.2.0", "openapi: 3.1.0\ninfo: '{{artifact.KEY}}'"]) expect(openAPIDocumentIssue(document)).toBeTruthy();
  expect(mcpSourceIssue({url:"https://example.test",command:"npx"})).toBeTruthy();
});
it("Query 名区分大小写，拒绝重复与非法名称，保存只保留引用", () => {
  const row = { id: "stable-id", name: "access_key", value: "secret +&=中文" };
  const source = { type: "remote_mcp" as const, url: "https://example.test/mcp", auth: { type: "query" as const } };
  for (const name of ["", "bad name", "x\ny", "{{artifact.KEY}}", "a&b", "key=value"]) expect(rowIssue([{ ...row, name }], false, true)).toBeTruthy();
  expect(rowIssue([row, { ...row, id: "2" }], false, true)).toBeTruthy();
  expect(rowIssue([row, { ...row, id: "2", name: "ACCESS_KEY" }], false, true)).toBe("");
  expect(definitionIssue(source, [], [], "", [])).toBeTruthy();
  expect(definitionIssue(source, [], [], "", [row])).toBe("");
  const result = prepareMCPDefinition(source, [], [], "", "weather", ["current"], [row, { id: "ref", name: "tenant", value: "{{artifact.TENANT}}" }]);
  expect(result.personalValues).toEqual({ MCP_QUERY_STABLEID: row.value });
  expect(result.content.mcpServers.weather).toEqual({ ...source, query: { access_key: "{{artifact.MCP_QUERY_STABLEID}}", tenant: "{{artifact.TENANT}}" }, allowedTools: ["current"] });
  expect(JSON.stringify(result.content)).not.toContain(row.value);
  expect(queryTemplatesIssue({ access_key: row.value })).toBeTruthy();
  expect(queryTemplatesIssue(result.content.mcpServers.weather.query)).toBe("");
  expect(previewSource({ ...source, auth: { type: "none" }, query: { access_key: "stale" } }, [], []).query).toBeUndefined();
  expect(mcpSourceIssue({ ...initialLocalMCP(), args: ["package"], query: { access_key: "{{artifact.KEY}}" } })).toBeTruthy();
});
it("OAuth raw Secret仅成为个人参数，显式引用与Bearer引用不重复存储", () => {
  const source={type:"remote_mcp" as const,url:"https://example.test",auth:{type:"oauth" as const,oauth:{clientId:"client"}}};
  const raw=prepareMCPDefinition(source,[],[],"raw-secret","tools"); expect(raw.personalValues).toEqual({MCP_OAUTH_CLIENT_SECRET:"raw-secret"}); expect(JSON.stringify(raw.content)).not.toContain("raw-secret");
  expect(prepareMCPDefinition(source,[],[],"{{artifact.SECRET}}","tools").personalValues).toEqual({});
  const header=prepareMCPDefinition({...source,auth:{type:"header"}},[{id:"x",name:"Authorization",value:"Bearer {{artifact.API_KEY}}"}],[],"","tools"); expect(header.personalValues).toEqual({}); expect(header.content.mcpServers.tools.headers?.Authorization).toBe("Bearer {{artifact.API_KEY}}");
  expect(previewSource({...source,headers:{Should:"drop"}},[],[]).headers).toBeUndefined();
});
