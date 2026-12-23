// 接收根代理逐项核实的业务证据；不推导相邻路由、不改变 route-matrix。
// node fixtures/tdesign-migration/route-business-evidence.mjs <evidence.json>
import assert from 'node:assert/strict';
import {readFile,writeFile,mkdir} from 'node:fs/promises';
import {resolve,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';
const web=resolve(dirname(fileURLToPath(import.meta.url)),'../..');
assert.ok(process.argv[2],'必须提供根代理核实后的 evidence.json');
const evidence=JSON.parse(await readFile(resolve(process.argv[2]),'utf8'));
const manifest=JSON.parse(await readFile(resolve(web,'fixtures/tdesign-migration/migration-manifest.json'),'utf8'));
assert.equal(evidence.schemaVersion,1);
assert.equal(evidence.evidenceLayer,'real-browser-deployed');
assert.ok(evidence.deployment?.baseUrl);assert.ok(evidence.deployment?.sourceRelation,'必须声明当前部署与main的关系');
assert.ok(Array.isArray(evidence.actions));
for(const action of evidence.actions){
 assert.ok(manifest.routes.some(route=>route.path===action.route),`路由不在manifest: ${action.route}`);
 for(const key of ['id','actualPath','action','expected','observed','status','scope','performedAt','evidenceReference'])assert.ok(typeof action[key]==='string'&&action[key].trim(),`动作缺少字段 ${key}`);
 assert.ok(['passed','blocked','failed','observed'].includes(action.status));
 assert.ok(action.actualPath.startsWith('/'),'actualPath只能记录路径，不记录cookie或凭据');
 assert.equal(action.sourceRevisionVerified,false,'本次不具备部署main的证明，不能声明main验证');
}
const out=resolve(web,'../../../output/verification/tdesign-all-routes');await mkdir(out,{recursive:true});
await writeFile(resolve(out,'deployed-business-evidence.json'),JSON.stringify({...evidence,coverageRule:'仅逐项动作证据；不等于路由全业务、所有角色、所有失败分支或main代码通过'},null,2));
const routes=[...new Set(evidence.actions.map(a=>a.route))];
console.log(JSON.stringify({actions:evidence.actions.length,explicitRoutes:routes,statuses:evidence.actions.reduce((acc,a)=>(acc[a.status]=(acc[a.status]||0)+1,acc),{}),mainVerified:false}));
