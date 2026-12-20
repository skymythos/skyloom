/** ID 索引只保存宿主原对象；提供稳定 selector 时不投影正文或 runtime 元数据。 */
export function indexAssistantThreadItems<T>(
  items: readonly T[],
  getMessage: (item: T) => { id?: string },
  getMessageId?: (item: T) => string,
): Map<string, T> {
  const result = new Map<string, T>();
  for (const item of items) {
    const id = getMessageId ? getMessageId(item) : getMessage(item).id;
    if (!id) throw new Error("Assistant thread message needs a stable id");
    if (result.has(id)) throw new Error(`Duplicate assistant thread message id: ${id}`);
    result.set(id, item);
  }
  return result;
}
