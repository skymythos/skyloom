const materializedBuffers = new WeakMap<File, Promise<ArrayBuffer>>();

function readFileBytes(file: File): Promise<ArrayBuffer> {
  if (typeof file.arrayBuffer === "function") {
    return file.arrayBuffer();
  }
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(reader.error ?? new Error("file_read_failed"));
    reader.onload = () => resolve(reader.result instanceof ArrayBuffer ? reader.result : new ArrayBuffer(0));
    reader.readAsArrayBuffer(file);
  });
}

/**
 * 在 paste 事件同步周期内提取剪贴板文件并立即启动字节读取，防止异步打开上传弹窗后剪贴板句柄失效。
 */
export function extractClipboardFiles(clipboard: DataTransfer | null): File[] {
  if (!clipboard) return [];
  const direct = Array.from(clipboard.files ?? []);
  const rawFiles = direct.length > 0
    ? direct
    : Array.from(clipboard.items ?? []).flatMap((item) => item.kind === "file" ? [item.getAsFile()].filter((file): file is File => Boolean(file)) : []);
  const stamp = Date.now();
  return rawFiles.map((file, index) => {
    // 必须在 paste 事件同步周期内启动读取，锁定底层剪贴板字节流。
    const bytesPromise = readFileBytes(file);
    void bytesPromise.catch(() => undefined);
    const trimmed = file.name.trim();
    const renamed = trimmed && !/^image\.[a-z0-9]+$/i.test(trimmed)
      ? file
      : new File(
          [file],
          `pasted-image-${stamp}-${index + 1}.${file.type.split("/")[1]?.replace(/[^a-z0-9]/gi, "") || trimmed.split(".").at(-1) || "png"}`,
          { type: file.type, lastModified: file.lastModified },
        );
    materializedBuffers.set(renamed, bytesPromise);
    return renamed;
  });
}

export function getMaterializedFileBytes(file: File): Promise<ArrayBuffer> | undefined {
  return materializedBuffers.get(file);
}
