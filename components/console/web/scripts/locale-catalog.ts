import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { parse } from "@babel/parser";
import type { Plugin } from "vite";

const registry = "virtual:console-i18n";
const boot = "virtual:console-boot-catalog";
const testLocales = "virtual:console-test-locales";
const locales = ["zh-CN", "en"] as const;

/** 只解释目录中的对象、字符串和导入，拒绝执行函数或任意源码。文案仍只在原目录维护。 */
export function readCatalog(entry: string, onFile: (file: string) => void = () => undefined) {
  const cache = new Map<string, ReturnType<typeof parse>>();
  function source(file: string) {
    if (!cache.has(file)) {
      onFile(file);
      cache.set(file, parse(readFileSync(file, "utf8"), { sourceType: "module", plugins: ["typescript"] }));
    }
    return cache.get(file)!;
  }
  function named(file: string, name: string): unknown {
    for (const statement of source(file).program.body) {
      if (statement.type === "ImportDeclaration" && statement.importKind !== "type") {
        const imported = statement.specifiers.find(item => item.type === "ImportSpecifier" && item.local.name === name);
        if (imported?.type === "ImportSpecifier") {
          const importedName = imported.imported.type === "Identifier" ? imported.imported.name : imported.imported.value;
          return named(resolve(dirname(file), `${statement.source.value}.ts`), importedName);
        }
      }
      const declaration = statement.type === "ExportNamedDeclaration" ? statement.declaration : statement;
      if (declaration?.type !== "VariableDeclaration") continue;
      const variable = declaration.declarations.find(item => item.id.type === "Identifier" && item.id.name === name);
      if (variable?.init) return value(file, variable.init);
    }
    throw new Error(`Unknown catalog binding: ${file}:${name}`);
  }
  function value(file: string, node: any): unknown {
    switch (node.type) {
      case "TSAsExpression": case "TSSatisfiesExpression": return value(file, node.expression);
      case "StringLiteral": return node.value;
      case "Identifier": return named(file, node.name);
      case "ObjectExpression": return object(file, node.properties);
      default: throw new Error(`Unsupported catalog expression: ${file}:${node.type}`);
    }
  }
  function object(file: string, properties: any[]): Record<string, unknown> {
    const result: Record<string, unknown> = {};
    for (const property of properties) {
      if (property.type === "SpreadElement") { Object.assign(result, value(file, property.argument)); continue; }
      if (property.type !== "ObjectProperty" || property.computed) throw new Error(`Unsupported catalog property: ${file}`);
      const name = property.key.type === "Identifier" ? property.key.name : property.key.value;
      result[name] = value(file, property.value);
    }
    return result;
  }
  return named(entry, "messages") as Record<string, Record<typeof locales[number], unknown>>;
}

function commonPrefixLength(a: string, b: string): number {
  const limit = Math.min(a.length, b.length);
  let i = 0;
  while (i < limit && a.charCodeAt(i) === b.charCodeAt(i)) i++;
  return i;
}

/**
 * 仅返回安全索引，临时编码字符串在 IIFE 执行完毕后释放；
 * 按原始顺序执行前缀差分编码，保持键枚举顺序与零额外闭包开销。
 */
export function keyIndexSource(keys: readonly string[]): string {
  if (keys.length === 0) return "Object.create(null)";
  if (keys.some((key) => key.includes("|") || key.includes("~"))) {
    return `((keys)=>{const index=Object.create(null);for(let i=0;i<keys.length;i++)index[keys[i]]=i;return index;})(${JSON.stringify(keys)})`;
  }
  let previous = "";
  const parts: string[] = [];
  for (const key of keys) {
    const prefix = commonPrefixLength(previous, key);
    parts.push(prefix > 0 ? `${prefix.toString(36)}~${key.slice(prefix)}` : key);
    previous = key;
  }
  const encoded = parts.join("|");
  return `((s)=>{const r=Object.create(null);let p="",a=0,i=0,e,d;for(;a<=s.length;i++){e=s.indexOf("|",a);if(e<0)e=s.length;d=s.indexOf("~",a);p=d>=0&&d<e?p.slice(0,parseInt(s.slice(a,d),36))+s.slice(d+1,e):s.slice(a,e);r[p]=i;a=e+1;}return r;})(${JSON.stringify(encoded)})`;
}

export function localeCatalog(): Plugin {
  let root = "";
  let building = false;
  let cachedCatalog: ReturnType<typeof readCatalog> | undefined;
  const watchedFiles = new Set<string>();
  function loadCatalog(onFile: (file: string) => void) {
    if (!cachedCatalog) {
      cachedCatalog = readCatalog(resolve(root, "src/lib/i18n/catalog-source.ts"), file => {
        watchedFiles.add(file);
        onFile(file);
      });
    } else {
      for (const file of watchedFiles) onFile(file);
    }
    return cachedCatalog;
  }
  return {
    name: "fusion-locale-catalog",
    configResolved(config) { root = config.root; building = config.command === "build"; },
    resolveId(id) { return id === boot || id === registry || id === testLocales ? `\0${id}` : undefined; },
    load(id) {
      if (id === `\0${registry}`) {
        const catalog = loadCatalog(file => this.addWatchFile(file));
        const index = keyIndexSource(Object.keys(catalog));
        if (building) {
          const chinese = JSON.stringify(Object.values(catalog).map(message => message["zh-CN"]));
          const english = JSON.stringify(Object.values(catalog).map(message => message.en));
          const zhRef = this.emitFile({ type: "asset", name: "console-locale-zh-CN.json", source: chinese });
          const enRef = this.emitFile({ type: "asset", name: "console-locale-en.json", source: english });
          return `export const keyIndex=${index};export const defaultCatalog=null;const urls={"zh-CN":import.meta.ROLLUP_FILE_URL_${zhRef},"en":import.meta.ROLLUP_FILE_URL_${enRef}};export const loadLocaleCatalog=locale=>{const store=globalThis.__FUSION_LOCALE_FETCH__;const prefetched=store?.[locale];if(prefetched&&store)delete store[locale];return(prefetched??fetch(urls[locale],{credentials:"same-origin"})).then(response=>{if(!response.ok)throw new Error("language_catalog_unavailable");return response.json();});};`;
        }
        const chinese = Object.values(catalog).map(message => message["zh-CN"]);
        const url = JSON.stringify("/__fusion_locales/en.json");
        return `export const keyIndex=${index};export const defaultCatalog=${JSON.stringify(chinese)};const englishUrl=${url};export const loadLocaleCatalog=locale=>locale==="zh-CN"?Promise.resolve(defaultCatalog):fetch(englishUrl,{credentials:"same-origin"}).then(response=>{if(!response.ok)throw new Error("language_catalog_unavailable");return response.json();});`;
      }
      if (id === `\0${boot}`) {
        const catalog = loadCatalog(file => this.addWatchFile(file));
        const copies = Object.fromEntries(locales.map(locale => [locale, { loading: catalog["common.loading"][locale], failed: catalog["consoleError.application"][locale], retry: catalog["consoleError.reload"][locale] }]));
        return `export const bootMessages=${JSON.stringify(copies)};`;
      }
      if (id === `\0${testLocales}`) {
        const catalog = loadCatalog(file => this.addWatchFile(file));
        const values = Object.values(catalog);
        const payloads = {
          "zh-CN": values.map(message => message["zh-CN"]),
          en: values.map(message => message.en),
        };
        return `export const testCatalogs=${JSON.stringify(payloads)};`;
      }
      return;
    },
    transformIndexHtml: {
      order: "post",
      handler(html, ctx) {
        if (!building || !ctx.bundle) return html;
        const entries = Object.values(ctx.bundle);
        const zhAsset = entries.find((item) => item.type === "asset" && /(?:^|\/)console-locale-zh-CN(?:-[^/]+)?\.json$/.test(item.fileName));
        const enAsset = entries.find((item) => item.type === "asset" && /(?:^|\/)console-locale-en(?:-[^/]+)?\.json$/.test(item.fileName));
        if (!zhAsset || !enAsset) return html;
        const script = `    <script>(function(){try{var l=localStorage.getItem("fusion-language")==="en"?"en":"zh-CN";var u=l==="en"?${JSON.stringify(`/${enAsset.fileName}`)}:${JSON.stringify(`/${zhAsset.fileName}`)};(window.__FUSION_LOCALE_FETCH__=window.__FUSION_LOCALE_FETCH__||{})[l]=fetch(u,{credentials:"same-origin"});}catch(_){}})();</script>\n`;
        if (html.includes(script)) return html;
        return html.includes("  </head>") ? html.replace("  </head>", `${script}  </head>`) : html.replace("</head>", `${script}</head>`);
      },
    },
    configureServer(server) {
      server.middlewares.use((request, response, next) => {
        if (request.url?.split("?")[0] !== "/__fusion_locales/en.json") return next();
        try {
          const catalog = readCatalog(resolve(root, "src/lib/i18n/catalog-source.ts"));
          response.setHeader("Content-Type", "application/json; charset=utf-8");
          response.setHeader("Cache-Control", "no-store");
          response.end(JSON.stringify(Object.values(catalog).map(message => message.en)));
        } catch (error) { next(error); }
      });
    },
    handleHotUpdate({ file, server }) {
      if (!file.includes("/lib/i18n/")) return;
      cachedCatalog = undefined;
      watchedFiles.clear();
      for (const id of [registry, boot, testLocales]) {
        const module = server.moduleGraph.getModuleById(`\0${id}`);
        if (module) server.moduleGraph.invalidateModule(module);
      }
      server.ws.send({ type: "full-reload" });
      return [];
    },
  };
}
