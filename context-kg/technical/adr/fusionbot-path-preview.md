---
type: Architecture Decision
title: Fusion Bot 路径预览
description: 通过单一 Console 域名和路径路由提供个人 Sandbox 的 HTML 文件及 Web 端口预览。
tags: [fusionbot, preview, same-origin, sandbox]
status: stable
updated: 2026-10-19
sources:
  - id: preview-http-handler
    resource: ../../../components/control-plane/internal/transport/httpapi/projectide/embedded.go
    title: 路径预览鉴权与 HTML 文件 handler
  - id: preview-content-adapter
    resource: ../../../components/control-plane/internal/transport/httpapi/projectide/preview_content.go
    title: 文档与资源路径适配
  - id: runner-preview-files
    resource: ../../../components/agent-runner/internal/ide/project/project_ide_files.go
    title: Runner 只读项目文件服务
---

# Fusion Bot 路径预览

## 背景

项目页面需要在 Fusion Console 内查看，且个人 Sandbox 中的 HTML 文件和运行中的 Web 服务都应复用同一入口。独立预览域需要额外 DNS、TLS 与部署配置；同源内容也处在 Console 的浏览器信任域，不能把它描述为来源隔离。

## 决定

使用单一 Console 域名下的路径路由提供两类预览：Sandbox HTML 文件通过 `/__fusion_preview/workspaces/{workspace}/conversations/{conversation}/files/{scope}/{path}` 只读读取；Web 服务通过同前缀的 `ports/{port}/` 代理。文件路径支持四种既定 scope，Runner 直接安全 serve 工作区中的文件，不要求项目启动 HTTP 服务。

预览能力常开，不设置 `previewMode`、`previewBaseURL`、`FUSION_PREVIEW_MODE`、`FUSION_PREVIEW_BASE_URL`，也不保留独立域部署路线。Web 入口默认移除预览 base 后再转发；平台适配文档及 HTML/CSS 资源 URL、文档 `fetch`/XHR、WebSocket、EventSource 和 import map，使其继续位于预览路径下。API、SSE、二进制和 WebSocket 响应按流转发。

Console 登录会话、会话与 Workspace 授权、端口授权、owner 和 runtime generation 校验继续由控制面执行；长连接持续复验这些条件。平台 Cookie 不透传到上游，上游 `Set-Cookie` 不返回浏览器。预览仅面向本人可信的同源项目代码；它不提供来源隔离，不支持 Service Worker 或项目 Cookie/OAuth 登录，也不承诺任意 SSR 框架完全透明。平台不透明改写 `location.pathname`；依赖其匹配路由的客户端应用仍需支持子路径。

## 后果与边界

无需额外域名、DNS、证书或预览模式配置，也能预览静态 HTML 文件和常见路径化 Web 应用。项目脚本与 Console 同源，可能以当前用户身份调用平台能力；剥离代理请求中的平台凭据不能消除此浏览器信任边界。该合同记录代码目标，不代表已经部署或通过云端业务验收。

## 否决方案

不保留独立预览域及其模式开关、票据和泛域名运维；它增加配置并让同一能力依赖多套域名入口。不采用通用文本重写作为兼容承诺，也不宣称路径代理能隔离不可信项目或完整适配任意 SSR 应用。
