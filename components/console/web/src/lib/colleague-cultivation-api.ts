import {
  employeeCultivationGet,
  employeeCultivationSave,
  employeeCultivationPrepare,
  employeeCultivationEdit,
  employeeCultivationVerify,
  employeeCultivationApply,
} from "../api/generated/employee-cultivation/employee-cultivation";
import type { EmployeeCultivationApi } from "./employee-cultivation";
import { commandOptions } from "./colleague-wire";

type Command = Parameters<NonNullable<EmployeeCultivationApi["verifyCultivation"]>>[0];
const command = (input: Command) => ({
  workspaceId: input.workspaceId,
  employeeId: input.employeeId,
  expectedRevision: input.expectedRevision,
});

export const colleagueCultivationApi = {
  async cultivation(input, signal) {
    return (await employeeCultivationGet({ workspaceId: input.workspaceId, employeeId: input.employeeId }, { signal })).data;
  },
  async saveCultivation(input) {
    return (await employeeCultivationSave({ ...command(input), materials: input.materials, guidance: input.guidance }, commandOptions(input.idempotencyKey))).data;
  },
  async prepareCultivation(input) {
    return (await employeeCultivationPrepare({ ...command(input), expectedEmployeeRevision: input.expectedEmployeeRevision }, commandOptions(input.idempotencyKey))).data;
  },
  async editCultivation(input) {
    const changes = input.changes.map(({ id, title, after, tools, selected }) => ({ id, title, after, tools, selected }));
    return (await employeeCultivationEdit({ ...command(input), changes }, commandOptions(input.idempotencyKey))).data;
  },
  async verifyCultivation(input) {
    return (await employeeCultivationVerify(command(input), commandOptions(input.idempotencyKey))).data;
  },
  async applyCultivation(input) {
    return (await employeeCultivationApply({ ...command(input), expectedEmployeeRevision: input.expectedEmployeeRevision }, commandOptions(input.idempotencyKey))).data;
  },
} satisfies Required<EmployeeCultivationApi>;
