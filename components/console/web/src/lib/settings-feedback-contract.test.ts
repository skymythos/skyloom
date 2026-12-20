// @vitest-environment node
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { describe, expect, it } from "vitest";

const root = join(process.cwd(), "src");
const configurationFile = /(?:settings|configuration|account-profile|personal-environment-config|runtime-(?:image|provider))/;
const additionalConfigurationFiles = new Set([
  "pages/account-password-section.tsx", "pages/notification-connection-form.tsx",
  "pages/connector-credential-dialog.tsx", "components/skill-source-authorization.tsx", "pages/connector-mcp-parameters.tsx",
  "pages/connector-mcp-tools.tsx", "pages/builtin-mcp-policy-manager.tsx",
  "pages/account-preferences-page.tsx",
  "components/use-save-account-language.ts", "pages/onboarding-personal-connectors.tsx",
]);
const isConfigurationFile = (file: string) => configurationFile.test(relative(root, file)) || additionalConfigurationFiles.has(relative(root, file));
const saveLabel = /["'](?:common\.save|[\w.]+\.(?:save\w*|jiraOAuthSave|setDedicatedKey|rotateDedicatedKey))["']/i;

function sourceFiles(directory: string): string[] {
  return readdirSync(directory, { withFileTypes: true }).flatMap(entry => {
    const path = join(directory, entry.name);
    if (entry.isDirectory()) return sourceFiles(path);
    return /\.(?:ts|tsx)$/.test(entry.name) && !/\.test\./.test(entry.name) ? [path] : [];
  });
}

function violations(code: string) {
  const rawSaves = [...code.matchAll(/<(?:Button|button)\b[\s\S]*?<\/(?:Button|button)>/g)].filter(match => saveLabel.test(match[0]));
  const silentMutations = [...code.matchAll(/\bconst\s+(?:save\w*|configure\w*)\s*=\s*(?:useMutation|useConsoleStateMutation)\s*(?:<[^;]*?>)?\s*\(/g)];
  return [...rawSaves.map(() => "保存操作绕过 SaveButton"), ...silentMutations.map(() => "配置提交绕过 useSettingsMutation")];
}

const indirectOwners: Record<string, string> = {
  "pages/embedding-gateway-settings-page.tsx": "pages/use-embedding-operations.ts",
  "pages/runtime-image-dialogs.tsx": "pages/runtime-image-catalog.tsx",
  "components/personal-environment-config.tsx": "pages/development-environments-page.tsx",
};

describe("配置保存反馈架构合同", () => {
  it("识别原先只有禁用/保存中文案、没有统一结果反馈的写法", () => {
    expect(violations('const save = useMutation({ mutationFn: saveConfig }); <Button disabled={save.isPending}>{save.isPending ? t("common.saving") : t("common.save")}</Button>')).toEqual(["保存操作绕过 SaveButton", "配置提交绕过 useSettingsMutation"]);
    expect(violations('const save = useSettingsMutation({ mutationFn: saveConfig }); <SaveButton pending={save.isPending}>{t("common.save")}</SaveButton>')).toEqual([]);
    expect(violations('<Button onClick={cancel}>{t("common.cancel")}</Button>')).toEqual([]);
  });

  it("设置页、配置弹窗和新增同类入口不能自行拼保存按钮或使用静默保存 mutation", () => {
    const failures = ["pages", "components"].flatMap(directory => sourceFiles(join(root, directory)))
      .filter(isConfigurationFile)
      .flatMap(file => violations(readFileSync(file, "utf8")).map(message => `${relative(root, file)}: ${message}`));
    expect(failures).toEqual([]);
  });

  it("即时语言与自动学习配置同样接入统一保存反馈", () => {
    for (const file of ["components/use-save-account-language.ts", "components/role-memory-panel.tsx"]) {
      expect(readFileSync(join(root, file), "utf8"), file).toMatch(/\buseSettingsMutation\s*\(/);
    }
  });

  it("保存按钮所在配置模块有统一结果反馈的直接或已登记调用方", () => {
    const failures = ["pages", "components"].flatMap(directory => sourceFiles(join(root, directory)))
      .filter(isConfigurationFile)
      .filter(file => /<SaveButton\b/.test(readFileSync(file, "utf8")))
      .filter(file => {
        const owner = indirectOwners[relative(root, file)];
        return !/\buseSettingsMutation\s*(?:<[^;]*?>)?\s*\(/.test(readFileSync(file, "utf8")) && !(owner && /\buseSettingsMutation\s*(?:<[^;]*?>)?\s*\(/.test(readFileSync(join(root, owner), "utf8")));
      }).map(file => relative(root, file));
    expect(failures).toEqual([]);
  });
});
