import {readFile,writeFile} from 'node:fs/promises';
import {resolve,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';
const web=resolve(dirname(fileURLToPath(import.meta.url)),'../..');
const out=resolve(web,'../../../output/verification/tdesign-all-routes');
const matrix=JSON.parse(await readFile(resolve(out,'route-matrix.json'),'utf8'));
const tests=JSON.parse(await readFile(resolve(out,'page-tests.json'),'utf8'));
const contracts=JSON.parse(await readFile(resolve(out,'route-contract-tests.json'),'utf8'));
tests.testResults.push(...contracts.testResults);
tests.numTotalTests+=contracts.numTotalTests;tests.numPassedTests+=contracts.numPassedTests;tests.numFailedTests+=contracts.numFailedTests;tests.success=tests.success&&contracts.success;
for(const route of matrix.matrix){
 route.executedTests=tests.testResults.filter(test=>route.testEvidence.some(e=>test.name.endsWith(e.file))).map(test=>({file:test.name.slice(web.length+1),status:test.status,cases:test.assertionResults.map(a=>({title:a.fullName,status:a.status,failureMessages:a.failureMessages}))}));
 route.testStatus=route.executedTests.length?route.executedTests.every(t=>t.status==='passed')?'passed':'failed':'not-covered';
 const concrete=route.path.replace(':workspaceId','workspace-b').replace(':taskId','task-b').replace(':knowledgeBaseId','base-b').replace(':runId','run-b');
 const assertions=route.executedTests.flatMap(t=>t.cases.filter(c=>!t.file.endsWith('route-contract.test.tsx') || c.title.includes(concrete) || (route.path.endsWith('/my-ai')&&c.title.includes('MyAiRoute')) || (route.path.endsWith('/context')&&c.title.includes('ObservabilityContextPage'))).map(c=>({...c,file:t.file})));
 route.assertionDimensions={
  mainAction:assertions.filter(c=>/create|save|publish|run |start|submit|edit|collaborat|preserves workspace|redirect|canonical/i.test(c.title)),
  errorState:assertions.filter(c=>/error|fail|reject|empty|loading|pending|retry|unavailable/i.test(c.title)),
  authorization:assertions.filter(c=>/permission|unauthor|forbidden|identity failure|read.only|denied|admin|owner/i.test(c.title)),
  queryScope:assertions.filter(c=>/workspace|scope|owner|cache|parameter/i.test(c.title))
 };
 route.evidenceBoundary='component-or-route-contract; dimension tags are title-based discovery and require assertion review; not browser or backend acceptance';
 route.businessAcceptance='unverified';
}
await writeFile(resolve(out,'route-matrix.json'),JSON.stringify(matrix,null,2));
await writeFile(resolve(out,'route-test-summary.json'),JSON.stringify({note:'页面单测通过不等于浏览器、真实后端或逐路由业务全覆盖。',success:tests.success,total:tests.numTotalTests,passed:tests.numPassedTests,failed:tests.numFailedTests,routes:matrix.matrix.map(r=>({path:r.path,kind:r.kind,testStatus:r.testStatus,testCases:r.executedTests.reduce((n,t)=>n+t.cases.length,0)}))},null,2));
console.log(JSON.stringify({total:tests.numTotalTests,passed:tests.numPassedTests,failed:tests.numFailedTests,routeTestsCovered:matrix.matrix.filter(r=>r.executedTests.length).length}));
