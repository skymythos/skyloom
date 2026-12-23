import { LocalizedError } from "./i18n-errors";
import { systemSkillSettingsGet, systemSkillSettingsSave } from "../api/generated/capability/capability";
import { ApiClientError } from "../api/errors";

export type SkillSystemSetting = {
  capabilityId: string;
  system: boolean;
  enabled: boolean;
  revision: number;
  updatedAt: string | null;
};

export type SaveSkillSystemSettingInput = Pick<SkillSystemSetting, "capabilityId" | "system" | "enabled"> & {
  expectedRevision: number;
};

function requireData(data: SkillSystemSetting | undefined): SkillSystemSetting {
  if (data === undefined) throw new LocalizedError("skill.skillSystemApi.theSystemSkillSettingsResponseIsMissingData", undefined, { cause: new ApiClientError(200, "response.missing_data", "Response is missing data", undefined) });
  return data;
}

export async function getSkillSystemSetting(capabilityId: string): Promise<SkillSystemSetting> {
  return requireData((await systemSkillSettingsGet({ capabilityId }, { cache: "no-store" })).data);
}

export async function saveSkillSystemSetting(input: SaveSkillSystemSettingInput): Promise<SkillSystemSetting> {
  return requireData((await systemSkillSettingsSave(input, { cache: "no-store" })).data);
}
