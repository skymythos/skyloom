/** 过滤服务端默认占位进展文案，只在存在真实进展摘要时返回。 */
export function meaningfulThreadProgressSummary(summary?: string): string | undefined {
  const trimmed = summary?.trim();
  return trimmed && trimmed !== "交付已形成，等待核验" ? trimmed : undefined;
}
