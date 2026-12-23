import { useRef } from "react";
import { createRequestId } from "../lib/request-id";

// 同一提交内容在未知结果后保留命令身份，内容或期望版本变化时创建新身份。
export function useProjectCommandIdentity() {
  const commands = useRef<Record<string, { payload: string; key: string }>>({});
  return {
    key(operation: string, payload: unknown) {
      const fingerprint = JSON.stringify(payload);
      if (commands.current[operation]?.payload !== fingerprint) commands.current[operation] = { payload: fingerprint, key: createRequestId() };
      return commands.current[operation].key;
    },
    reset(operation: string) { delete commands.current[operation]; },
  };
}
