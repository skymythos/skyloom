import { readFile, writeFile, mkdir, readdir } from 'node:fs/promises';
import { resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
const web=resolve(dirname(fileURLToPath(import.meta.url)),'../..');
const out=resolve(web,'../../../output/verification/tdesign-all-routes');
const manifest=JSON.parse(await readFile(resolve(web,'fixtures/tdesign-migration/migration-manifest.json'),'utf8'));
async function parse(file,prefix='') {
 const text=await readFile(resolve(web,file),'utf8');const stack=[];const rows=[];
 for(const line of text.split('\n')) {
  if(line.includes('</Route>')) stack.pop();
  if(!/<Route\b/.test(line))continue;
  const path=line.match(/\bpath="([^"]*)"/)?.[1];const index=/\bindex\b/.test(line);
  const parent=stack.at(-1)||prefix;const full=path?.startsWith('/')?path:[parent,path].filter(Boolean).join('/');
  const component=line.match(/element=\{<([\w]+)/)?.[1]||'unknown';
  const kind=component==='Navigate'||/Redirect/.test(component)?'redirect':!line.trim().endsWith('/>')?'layout':'page';
  rows.push({path:full,index,component,kind,source:file});
  if(kind==='layout')stack.push(full);
 }
 return rows;
}
const routes=[...await parse('src/app.tsx'),...await parse('src/pages/fusion-agents/routes.tsx','/w/:workspaceId/agents')];
const allFiles=[];async function walk(dir){for(const item of await readdir(dir,{withFileTypes:true})){const p=resolve(dir,item.name);if(item.isDirectory())await walk(p);else allFiles.push(p)}}await walk(resolve(web,'src'));
const tests=allFiles.filter(p=>/\.test\.[tj]sx?$/.test(p));
const testSources=new Map(await Promise.all(tests.map(async p=>[p,await readFile(p,'utf8')])));
const matrix=[];
for(const entry of manifest.routes){
 const current=routes.filter(r=>r.path===entry.path);let source='';try{source=await readFile(resolve(web,entry.pageFile),'utf8')}catch{}
 const aliases=entry.path.endsWith('/my-ai')?['my-ai-page.test.tsx','route-contract.test.tsx']:entry.path.endsWith('/agents/flows/:flowId')?['fusion-agents.test.tsx','editor-feedback.test.tsx','flow-api-section.test.tsx','flow-notifications.test.tsx']:entry.path.endsWith('/observability/:runId/context')?['route-contract.test.tsx']:entry.redirect||current[0]?.kind==='layout'?['route-contract.test.tsx','app-routing.test.tsx']:[];
 const related=tests.filter(p=>aliases.some(a=>p.endsWith('/'+a)) || p.includes(entry.pageFile.replace(/^src\//,'').replace(/\.tsx?$/,'')) || (testSources.get(p).includes(entry.pageComponent) && testSources.get(p).includes('import')));
 const evidence=[];for(const test of related){const t=await readFile(test,'utf8');evidence.push({file:test.slice(web.length+1),cases:[...t.matchAll(/(?:it|test)\("([^"]+)"/g)].map(m=>m[1])})}
 matrix.push({...entry,current,kind:current[0]?.kind||'not-matched',testEvidence:evidence,actionLabels:[...source.matchAll(/(?:label|title)="([^"]+)"/g)].map(m=>m[1]),businessAcceptance:'unverified',requiredChecks:entry.redirect?['目标导航与参数保留']:['主动作及结果','加载/空/失败状态','权限拒绝','workspace查询隔离']});
}
await mkdir(out,{recursive:true});await writeFile(resolve(out,'route-matrix.json'),JSON.stringify({generatedAt:new Date().toISOString(),manifestCount:manifest.routes.length,currentCount:routes.length,routes,matrix},null,2));
await writeFile(resolve(out,'route-matrix.md'),'# 全路由验收矩阵\n\n静态盘点与测试证据映射，未执行用例不标通过。路由组和重定向不计业务页。\n\n|路由|类型|组件|现有测试数|业务验收|\n|---|---|---|---:|---|\n'+matrix.map(r=>`|${r.path}|${r.kind}|${r.pageComponent}|${r.testEvidence.reduce((n,t)=>n+t.cases.length,0)}|待执行|`).join('\n')+'\n');
console.log(JSON.stringify({manifest:manifest.routes.length,current:routes.length,unmatched:matrix.filter(r=>!r.current.length).map(r=>r.path),out}));
