import ConfigProvider from "tdesign-react/es/config-provider/ConfigProvider";
import type { GlobalConfigProvider } from "tdesign-react/es/config-provider/type";
import zhCN from "tdesign-react/es/locale/zh_CN";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useConsolePreferences, type ConsoleLanguage } from "../console-preferences";

type TDesignLocaleBundle = typeof zhCN;
let cachedEnLocale: TDesignLocaleBundle | undefined;

function loadEnLocale(): Promise<TDesignLocaleBundle> {
  if (cachedEnLocale) return Promise.resolve(cachedEnLocale);
  return import("tdesign-react/es/locale/en_US").then((module) => {
    cachedEnLocale = module.default;
    return module.default;
  });
}

/** 浮层统一挂到 document.body：主题属性写在 document 根节点，Portal 因此能继承同一套 token。 */
function attachToBody(): HTMLElement {
  return document.body;
}

/**
 * 构造 TDesign 全局配置。导出为纯函数，方便测试断言语言、浮层容器与 classPrefix 合同。
 */
function createTDesignGlobalConfig(
  language: ConsoleLanguage,
  englishLocale: TDesignLocaleBundle | undefined = cachedEnLocale,
): GlobalConfigProvider {
  const locale = language === "en" && englishLocale ? englishLocale : zhCN;
  return {
    classPrefix: "t",
    attach: { dialog: attachToBody, drawer: attachToBody, popup: attachToBody },
    ...locale,
  };
}

/**
 * 应用级 TDesign 配置适配。语言沿用 ConsolePreferences，主题经 `theme-mode` 属性在根节点同步
 * （见 console-preferences.tsx），这里不建立第二个主题偏好源。仅按需异步加载英文 locale。
 */
export function TDesignProvider({ children }: { children: ReactNode }) {
  const { language } = useConsolePreferences();
  const [enLocale, setEnLocale] = useState<TDesignLocaleBundle | undefined>(() => cachedEnLocale);
  useEffect(() => {
    if (language !== "en" || cachedEnLocale) return;
    let active = true;
    void loadEnLocale().then((loaded) => {
      if (active) setEnLocale(loaded);
    });
    return () => { active = false; };
  }, [language]);
  const globalConfig = useMemo(() => createTDesignGlobalConfig(language, enLocale), [language, enLocale]);
  return <ConfigProvider globalConfig={globalConfig}>{children}</ConfigProvider>;
}
