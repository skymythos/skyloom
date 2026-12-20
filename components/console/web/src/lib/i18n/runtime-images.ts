import type { MessageCatalog } from "../i18n-types";

export const runtimeImageMessages = {
  "runtime.images.defaultImage": { "zh-CN": "默认镜像", en: "Default image" },
  "runtime.images.defaultFor": { "zh-CN": "{{name}}默认镜像", en: "{{name}} default image" },
  "runtime.images.list": { "zh-CN": "镜像列表", en: "Image list" },
  "runtime.images.actions": { "zh-CN": "操作", en: "Actions" },
  "runtime.images.name": { "zh-CN": "镜像名称", en: "Image name" },
  "runtime.images.reference": { "zh-CN": "镜像地址", en: "Image reference" },
  "runtime.images.unpinned": { "zh-CN": "未固定 Digest", en: "Digest not pinned" },
  "runtime.images.digestHint": { "zh-CN": "使用 registry/image@sha256:… 固定版本，避免标签更新改变镜像内容。", en: "Use registry/image@sha256:… to pin a version independently of tag updates." },
} satisfies MessageCatalog;
