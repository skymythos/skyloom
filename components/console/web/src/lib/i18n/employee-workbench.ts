import type { MessageCatalog } from "../i18n-types";

export const employeeWorkbenchMessages = {
  "employee.workbench.definition": {"zh-CN": "员工定义", "en": "Definition"},
  "employee.workbench.dependencies": {"zh-CN": "绑定能力", "en": "Bound capabilities"},
  "employee.workbench.unavailable": {"zh-CN": "员工定义暂不可用", "en": "Employee definition unavailable"},
  "employee.workbench.train": {"zh-CN": "训练员工定义", "en": "Train employee definition"},
  "employee.workbench.trainGoal": {"zh-CN": "训练目标", "en": "Training goal"},
  "employee.workbench.trainAnalyze": {"zh-CN": "分析训练方案", "en": "Analyze training plan"},
  "employee.workbench.trainPreview": {"zh-CN": "训练方案", "en": "Training plan"},
  "employee.workbench.returnDefinition": {"zh-CN": "返回员工定义", "en": "Return to definition"},
  "employee.workbench.trainingDenied": {"zh-CN": "当前员工不可训练，请检查启用状态和访问权限。", "en": "This employee is unavailable for training. Check its status and access."},
  "employee.workbench.target": {"zh-CN": "训练来源员工", "en": "Training source employee"},
  "employee.workbench.noDependencies": {"zh-CN": "暂无绑定能力", "en": "No bound capabilities"},
  "employee.workbench.trainingConflict": { "zh-CN": "员工或定义已更新，请返回员工定义重新发起训练。", en: "The employee or definition changed. Return to its definition and start training again." },
  "employee.workbench.trainingForbidden": { "zh-CN": "当前账号无权训练此员工。", en: "You do not have access to train this employee." },
  "employee.workbench.trainSteps": { "zh-CN": "训练步骤", en: "Training steps" },
  "employee.workbench.trainingTargetMissing": { "zh-CN": "训练记录缺少目标员工，无法恢复。", en: "This training record has no target employee and cannot be resumed." },
  "employee.workbench.trainResult": { "zh-CN": "训练结果", en: "Training results" },
  "employee.workbench.trainCredentials": { "zh-CN": "分析与训练使用你的个人模型凭据。缺少凭据时，请到个人凭据设置补齐，再重试。", en: "Analysis and training use your personal model credentials. Configure missing credentials and retry." },
  "employee.workbench.backEmployee": { "zh-CN": "返回员工定义", en: "Back to definition" },
  "employee.workbench.trainProgress": { "zh-CN": "训练进度", en: "Training progress" },
} satisfies MessageCatalog;
