/** 普通聊天输入预算；所有预算均按 UTF-8 字节计算。 */
export const CHAT_MESSAGE_MAX_BYTES = 32 << 10;
/**
 * 页面编写会把已允许上传承载的完整草稿冻结进用户消息：Skill 上限 1 MiB、
 * 模板上限 2 MiB。编写请求使用独立预算，同时保留有界总量，不做静默截断。
 */
export const AUTHORING_MESSAGE_MAX_BYTES = 4 << 20;

export function messageByteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

/** 编写请求使用独立预算；普通聊天仍保持 32 KiB。 */
export function messageByteLimit(authoring: boolean): number {
  return authoring ? AUTHORING_MESSAGE_MAX_BYTES : CHAT_MESSAGE_MAX_BYTES;
}
