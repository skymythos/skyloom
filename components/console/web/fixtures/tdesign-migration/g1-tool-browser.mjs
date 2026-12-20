// G1正式工具组件的浏览器证据脚本（production 构建产物，不是 dev 态）。
// 前置：node fixtures/tdesign-migration/build-g1-tool-probe.mjs
// 用法（在 components/console/web 下）：
//   node fixtures/tdesign-migration/g1-tool-browser.mjs --out /tmp/tds-g1
// 依赖 playwright-core：优先仓库状态目录 .fusion/local-verify/tools，其次环境变量 PLAYWRIGHT_CORE_DIR。
// 只读产物、只写 --out 目录；不访问真实后台，不冒充真实业务 E2E。
import { createServer } from "node:http";
import { mkdir, readdir, readFile, stat, writeFile } from "node:fs/promises";
import { existsSync } from "node:fs";
import { extname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const here = resolve(".");
const repo = resolve(here, "../../..");
const outDir = resolve(process.argv.includes("--out") ? process.argv[process.argv.indexOf("--out") + 1] : "/tmp/tds-g1");
const siteRoot = resolve(here, "../../../.fusion/local-verify/g1-probes");
const entry = join(siteRoot, "fixtures/tdesign-migration/g1-tool-probe.html");

if (!existsSync(entry)) {
  console.error(`缺少探针产物，请先运行 node fixtures/tdesign-migration/build-g1-tool-probe.mjs（期望 ${entry}）`);
  process.exit(2);
}

const coreDir = process.env.PLAYWRIGHT_CORE_DIR || join(repo, ".fusion/local-verify/tools/node_modules/playwright-core");
const { chromium } = await import(pathToFileURL(join(coreDir, "index.mjs")).href);

const CHROME_CANDIDATES = [
  process.env.FUSION_CHROME,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
].filter(Boolean);
const executablePath = CHROME_CANDIDATES.find((candidate) => existsSync(candidate));
if (!executablePath) {
  console.error("找不到 Chrome，请设置 FUSION_CHROME");
  process.exit(2);
}

const MIME = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png", ".json": "application/json" };
// 注入 production 构建的真实 CSS（含 @layer 顺序与 token 桥接），避免探针自带样式
// 因独立构建入口产生不同的层 emit 结果。要求先 `pnpm build`。
async function injectProductionCss(page) {
  const assetsDir = resolve(here, process.env.FUSION_PRODUCTION_ASSETS || "output/playwright/main-overlay-20261029/dist/assets");
  const candidates = (await readdir(assetsDir)).filter((name) => name.startsWith("index-") && name.endsWith(".css"));
  if (candidates.length === 0) throw new Error(`未找到 production CSS，请先 pnpm build（${assetsDir}）`);
  const withSize = await Promise.all(candidates.map(async (name) => ({ name, size: (await stat(join(assetsDir, name))).size })));
  withSize.sort((a, b) => b.size - a.size);
  const css = await readFile(join(assetsDir, withSize[0].name), "utf8");
  await page.addStyleTag({ content: css });
  // 注入后必须等样式真正生效再测量：只等 selector 出现会读到过渡中的 computed style
  // （曾测得 border-radius 0.58px / font-size 13.3px 这类半生效值）。
  await page.waitForFunction(() => {
    const style = getComputedStyle(document.documentElement);
    return document.querySelector("main") !== null
      && document.styleSheets.length > 0;
  }, null, { timeout: 15000 });
  await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done(null)))));
  // TDesign 组件带 `transition: all .2s linear`；注入 CSS 后 computed style 会先经过过渡值
  // （曾读到 border-radius 1.16px、font-size 13.28px 这类中间态），必须等过渡结束再测量。
  await page.waitForTimeout(450);
  return withSize[0].name;
}

const server = createServer(async (request,response)=>{try { const file=join(siteRoot,new URL(request.url,"http://localhost").pathname); const body=await readFile(file); response.writeHead(200,{"content-type":MIME[extname(file)]||"application/octet-stream"}).end(body); } catch {response.writeHead(404).end();}});
await new Promise(done=>server.listen(0,"127.0.0.1",done));
const browser=await chromium.launch({executablePath,headless:true});
const results=[];
await mkdir(outDir,{recursive:true});
try {
for(const width of [1024,1440,1920]) for(const narrow of [false,true]) {
 const context=await browser.newContext({viewport:{width,height:900},permissions:["clipboard-read","clipboard-write"]});
 const page=await context.newPage();const errors=[]; page.on("pageerror",e=>errors.push(e.message));
 await page.goto(`http://127.0.0.1:${server.address().port}/fixtures/tdesign-migration/g1-tool-probe.html${narrow?"?narrow=1":""}`);
 await injectProductionCss(page);
 await page.getByRole("button",{name:"持久工具结果 · 已完成"}).click();
 if(await page.getByTestId("tool-card").count()!==1) throw Error("duplicate card");
 await page.getByRole("button",{name:"复制输入",exact:true}).click();
 if(await page.evaluate(()=>navigator.clipboard.readText())!=='{ "kind": "project" }') throw Error("input copy");
 await page.getByRole("button",{name:"复制输出",exact:true}).click();
 if(await page.evaluate(()=>navigator.clipboard.readText())!=="long-output-".repeat(400)) throw Error("output copy");
 await page.getByRole("button",{name:"加载完整输出"}).click();
 await page.getByText("完整输出分页已加载").waitFor();
 const metrics=await page.evaluate(()=>({overflow:document.documentElement.scrollWidth>innerWidth,cardWidth:document.querySelector('.t-card').getBoundingClientRect().width,fontSize:getComputedStyle(document.querySelector('.t-card')).fontSize}));
 if(metrics.overflow||errors.length)throw Error(JSON.stringify({metrics,errors}));
 const name=`${width}-${narrow?"sidecar":"full"}`;await page.screenshot({path:join(outDir,name+'.png'),fullPage:true});results.push({name,...metrics,errors,copy:true,pager:true,cardCount:1});await context.close();
}
await writeFile(join(outDir,"results.json"),JSON.stringify(results,null,2));console.log(JSON.stringify(results));
}finally{await browser.close();server.close();}
