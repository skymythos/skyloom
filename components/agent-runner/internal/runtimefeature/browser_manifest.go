package runtimefeature

import _ "embed"

// browserReleaseJSON 与镜像构建共用固定制品清单，避免预装版本和运行时校验漂移。
//
//go:embed browser-manifest.json
var browserReleaseJSON []byte
