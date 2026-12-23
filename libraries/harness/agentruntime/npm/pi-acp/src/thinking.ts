export interface Thinking {
  current: string;
  levels: string[];
}

// CLI 是选项与当前值的来源；这里只校验，不裁剪菜单或改写强度。
export function projectThinking(current: string, levels: unknown): Thinking {
  if (!Array.isArray(levels) || levels.length > 32 || !levels.every((level) => typeof level === "string" && level.length > 0 && level.length <= 128))
    throw new Error("Pi CLI returned invalid thinking levels");
  if (new Set(levels).size !== levels.length || !levels.includes(current))
    throw new Error("Pi CLI returned an unsupported thinking level");
  return { current, levels: [...levels] };
}
