import type { MessageCatalog } from "../i18n-types";

export const catalog05Messages = {
  "catalog.connectorsPage.authorize": {"zh-CN":"授权","en":"Authorize"},
  "catalog.connectorsPage.searchConnectors": {"zh-CN":"搜索连接器","en":"Search connectors"},
  "catalog.connectorsPage.connectorType": {"zh-CN":"连接器类型","en":"Connector type"},
  "catalog.connectorsPage.allTypes": {"zh-CN":"全部类型","en":"All types"},
  "catalog.connectorsPage.clearFilters": {"zh-CN":"清除筛选","en":"Clear filters"},
  "catalog.connectorsPage.status": {"zh-CN":"状态","en":"Status"},
  "catalog.connectorsPage.authorized": {"zh-CN":"已授权","en":"Authorized"},
  "catalog.connectorsPage.notAuthorized": {"zh-CN":"未授权","en":"Not authorized"},
} as const satisfies MessageCatalog;
