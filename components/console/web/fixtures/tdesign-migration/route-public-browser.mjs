// 真实本地站点、全新匿名浏览器上下文；不读取/注入 cookie，不提交登录，不伪造 API。
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {readFile,mkdir,writeFile} from 'node:fs/promises';
import {resolve,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';
const require=createRequire(import.meta.url);
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright-core');
const web=resolve(dirname(fileURLToPath(import.meta.url)),'../..');const out=resolve(web,'../../../output/verification/tdesign-all-routes/public-browser');
const manifest=JSON.parse(await readFile(resolve(web,'fixtures/tdesign-migration/migration-manifest.json'),'utf8'));
const base=process.env.ROUTE_BASE_URL||'https://fusion.localhost';
const values={workspaceId:'route-fixture',organizationSlug:'route-fixture',token:'invalid-route-contract-token',runId:'route-run',taskId:'route-task',knowledgeBaseId:'route-base',flowId:'route-flow',assetId:'route-asset',capabilityId:'route-capability',environmentId:'route-environment',worknodeName:'route-node',enterpriseProvider:'lark',projectId:'route-project'};
const concrete=p=>p==='*'?'/route-unknown':p.replace(/:([a-zA-Z]+)/g,(_,k)=>values[k]||`route-${k}`).replace(/\/\*$/,'');
await mkdir(out,{recursive:true});
const browser=await chromium.launch({executablePath:process.env.FUSION_CHROME||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
const context=await browser.newContext({ignoreHTTPSErrors:true,viewport:{width:1440,height:1000}});
const mutations=[];await context.route('**/*',async route=>{if(!['GET','HEAD','OPTIONS'].includes(route.request().method())){mutations.push({url:new URL(route.request().url()).pathname,method:route.request().method()});return route.abort('blockedbyclient')}return route.continue()});
const results=[];
try{
 for(let start=0;start<manifest.routes.length;start+=4){await Promise.all(manifest.routes.slice(start,start+4).map(async entry=>{
 const page=await context.newPage();const path=concrete(entry.path);const errors=[];const responses=[];page.on('pageerror',e=>errors.push(e.message));page.on('response',r=>{if(new URL(r.url()).origin===base)responses.push({path:new URL(r.url()).pathname,status:r.status()})});
 const row={route:entry.path,path,kind:entry.redirect?'redirect':'page-or-layout',businessAcceptance:'unverified'};
 try{
 const response=await page.goto(base+path,{waitUntil:'domcontentloaded',timeout:30000});
 await page.getByRole('button',{name:'登录',exact:true}).or(page.getByRole('heading')).first().waitFor({timeout:10000}).catch(()=>{});
 const current=new URL(page.url());row.finalPath=current.pathname+current.search;row.status=response?.status();
 const protectedRoute=/^\/(?:w\/|account(?:\/|$))/.test(path);
 if(protectedRoute){await page.getByLabel('密码',{exact:true}).waitFor();assert.equal(current.pathname,'/login','匿名访问应进入登录页');assert.equal(current.searchParams.get('next'),path,'next 应保留原路由');assert.equal(await page.getByLabel('密码',{exact:true}).count(),1);row.assertion='anonymous guard: login + exact next + password control';row.statusResult='passed'}
 else if(path==='/'||path==='/login'){await page.getByLabel('密码',{exact:true}).waitFor();assert.equal(current.pathname,'/login');assert.equal(await page.getByLabel('邮箱',{exact:true}).count(),1);assert.equal(await page.getByLabel('密码',{exact:true}).count(),1);assert.equal(await page.getByRole('button',{name:'登录',exact:true}).count(),1);row.assertion='public login form reachable';row.statusResult='passed'}
 else if(path.startsWith('/invite/')){await page.getByRole('heading',{name:'邀请不可用'}).waitFor();await page.getByRole('link',{name:'返回登录',exact:true}).or(page.getByRole('button',{name:'返回登录',exact:true})).click();await page.getByLabel('密码',{exact:true}).waitFor();assert.equal(new URL(page.url()).pathname,'/login');row.statusResult='passed';row.assertion='invalid invitation renders explicit failure; return-login action reaches login form'}
 else if(path==='/role-im/identity'){await page.getByText('请先登录 Fusion，再回到此页面继续。',{exact:true}).waitFor();assert.equal(await page.getByRole('link',{name:'打开登录页面'}).count(),1);row.statusResult='passed';row.assertion='anonymous IM identity explicitly asks for login and exposes login action'}
 else if(path.startsWith('/o/')&&path.endsWith('/login')){await page.getByLabel('密码',{exact:true}).waitFor();assert.equal(await page.getByLabel('邮箱',{exact:true}).count(),1);row.statusResult='passed';row.assertion='organization login exposes email/password; no login submitted'}
 else{row.statusResult='observed';row.assertion='公开路由仅记录实际页面，不将未知预期判通过';row.visibleText=(await page.locator('body').innerText()).slice(0,1400)}
 if(start===0)await page.screenshot({path:resolve(out,`route-${manifest.routes.indexOf(entry)}.png`),fullPage:true});
 }catch(e){row.statusResult='failed';row.error=e.message}finally{row.pageErrors=errors;row.responses=responses;results.push(row);await page.close()}
 }));console.log(`anonymous routes ${Math.min(start+4,manifest.routes.length)}/${manifest.routes.length}`)}
 assert.equal(mutations.length,0,'浏览器出现被阻止的写请求，需单独调查');
}finally{await writeFile(resolve(out,'report.json'),JSON.stringify({base,createdAt:new Date().toISOString(),authentication:'fresh anonymous context; no cookies read or injected',mutations,results},null,2));await browser.close()}
if(results.some(r=>r.statusResult==='failed'))process.exitCode=1;
