---
type: Research
title: WeKnora 与 LightRAG 图界面源码核对
description: 记录 WeKnora 与 LightRAG 图谱交互的源码证据。
tags: [knowledge]
status: stable
updated: 2026-11-04
---

# WeKnora 与 LightRAG 图界面源码核对

核对日期：2026-09-25。本文保留固定版本的图谱交互源码证据。原 `output/knowledge-demo` 原型及 `output/knowledge-graph-design/research.md` 临时材料已不在当前工作区，不再作为可访问的交付或证据。本次只阅读两项目的官方仓库源码和文档；**没有运行或实际体验其产品界面**。下述“显示”“点击”等描述均为对源码所定义行为的判断，不是浏览器实测结论。引用锁定到本次读取的提交，避免 `main` 后续变化。

## 先分清两类图

WeKnora 现有两种容易混淆的图。实体关系知识图谱的[官方说明](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/docs/KnowledgeGraph.md)仍以 Neo4j Browser 的 `match (n) return (n)` 作为查看方式；其[较新的技术文档](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/website-docs/03-features/09-knowledge-graph.md)也区分实体关系图与 Wiki 页面链接图。下面核对的 `WikiBrowser.vue` 是后者：节点是 Wiki 页面，边是页面链接，**不能据此宣称 WeKnora 自带同样的实体关系图页**。LightRAG 的 WebUI 则有实体/边图查看器及其属性面板，二者可借鉴的对象不同。

## 源码可核对事实

| 维度 | WeKnora Wiki 页面链接图 | LightRAG WebUI 实体关系图 |
| --- | --- | --- |
| 画布与布局 | [`WikiBrowser.vue` 图视图](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L2191-L2218)是占据阅读区的 SVG 画布，搜索框悬浮左上，类型图例和操作浮层另置。其 [`renderGraph`](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L3759-L3855)保存旧节点坐标，新增邻居在锚点附近出现，避免局部扩展时旧图跳位；使用自写力导向模拟。 | [`GraphViewer.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/features/GraphViewer.tsx#L249-L309)以 Sigma 画布为主，左上叠加查询与节点搜索，左下叠加布局、缩放、全屏、设置，右上可显示属性面板，右下可显示图例。 [`LayoutsControl.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/LayoutsControl.tsx)含多种布局控制。 |
| 搜索定位 | [搜索框](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L2201-L2218)调用后端 Wiki 页面搜索；[`handleGraphRemoteSearch`、`handleGraphSearchSelect`](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L4680-L4776)有 200ms 防抖和旧响应抑制，目标不在当前子图时改载其一跳图，再飞行到目标并打开正文抽屉。 | [`GraphSearch.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/GraphSearch.tsx#L803-L859)在已加载图的节点标签上建 MiniSearch，支持前缀/模糊匹配；[`GraphViewer.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/features/GraphViewer.tsx#L218-L248)将搜索预览设为临时焦点，选中设为持久选择，并经 `FocusOnNode` 控制镜头。另有 [`GraphLabels.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/GraphLabels.tsx#L270-L310)选择查询标签/全图 `*`，与画布内节点搜索不是一回事。 |
| 焦点与邻居 | [`WikiBrowser.vue`](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L4181-L4224)单击选中并打开抽屉、双击切换一跳中心、Shift+单击追加邻居；悬停只高亮邻域。 [`loadBloomNeighbors`](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L3277-L3388)追加邻居并保留原视图坐标，超限按扩展批次裁剪，保护中心、最近锚点与当前选中节点；[图例](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L2340-L2377)还提供“扩展边界”和“返回概览”。 | [`GraphControl.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/GraphControl.tsx#L273-L318)定义节点/边悬停与选中、空白处清除选择；其[焦点 reducer](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/GraphControl.tsx#L1898-L2039)突出当前节点和一跳邻居，灰化其他节点，可隐藏无关边。属性面板还有[扩展与裁剪节点](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/PropertiesView.tsx#L257-L304)操作。 |
| 标签、相机 | WeKnora 的[节点绘制](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L4030-L4059)以页面类型着色、截断标题，按连接数取对数缩放半径；[缩放逻辑](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L4440-L4539)随缩放级别隐藏低连接节点标题，支持滚轮以指针为中心缩放和拖动画布；[适应视图](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L1092-L1137)在抽屉打开时给右侧留出 240px。其边是页面链接箭头，**没有实体关系谓词标签**。 | [`GraphViewer.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/features/GraphViewer.tsx#L139-L180)配置节点及边标签绘制，边事件在大图时关闭以减少拾取开销；[`FocusOnNode.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/FocusOnNode.tsx#L8-L50)在需要移动时调用 `gotoNode`；[`ZoomControl.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/ZoomControl.tsx#L11-L103)提供缩放、复位及旋转。源码能证明可切换边标签，不能证明所有缩放级别都可读。 |
| 详情与证据 | [图节点抽屉](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L2426-L2481)显示页面标题、类型、版本和正文；[`openGraphDrawer`](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/frontend/src/views/knowledge/wiki/WikiBrowser.vue#L1538-L1559)按 slug 取完整 Wiki 页面，正文中的链接仍能跳到别的图节点。这是**页面正文**，不能直接等同于实体关系的来源证据。 | [`PropertiesView.tsx`](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/PropertiesView.tsx#L23-L63)根据临时焦点或持久选择显示节点/边；[节点详情](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/PropertiesView.tsx#L308-L359)有 ID、标签、度数、属性和可跳转邻居，[边详情](https://github.com/HKUDS/LightRAG/blob/6702eea912b12df5ba831f58609470ca9da34cfc/lightrag_webui/src/components/graph/PropertiesView.tsx#L366-L428)有类型、源、目标和属性。`source_id` 是属性行，但此组件没有把它解引用为可阅读的原文片段。 |

## 对这次原型的直接建议

1. 保留旧研究的“检索定位 → 局部探索 → 可核验阅读”主线。参考 WeKnora 的搜索不在当前子图时切换局部视图、扩展邻居时保持已显示节点坐标；参考 LightRAG 的搜索预览与点击选中分离、选中节点的一跳邻域突出显示。
2. 把“查看邻居”和“追加邻居”作为明确的不同动作。前者替换焦点图，后者在当前图上增加节点；原型首屏保持一个可读的主题分组和少量关系，避免把全量节点等权摊开。扩展操作应给出已展示数量与尚有邻居的提示。
3. 节点类型用稳定颜色与小圆点表示；选中、悬停及邻居状态另用描边和明暗表示。画布标签优先给当前节点、邻居与高连接节点，关系谓词标签只在空间允许或聚焦时显示。关系要能在右侧以完整自然语言和方向呈现，不能只靠线条颜色。
4. 右侧详情应比两个参考产品更进一步：实体定义与别名、入/出关系列表、每条关系对应的文档标题和原文摘录及定位入口。WeKnora Wiki 的正文抽屉和 LightRAG 的原始 `source_id` 属性都**不足以单独证明关系**；本原型须明确展示实际证据片段与关系的绑定。这是 Fusion 的设计要求，不是对参考项目现成功能的描述。
5. 画布至少有“聚焦节点”“适应视图”“缩放”三个可理解的相机动作。搜索或点节点后调整镜头时给右侧详情留位；拖拽画布、拖动节点和点击空白应各有一致语义。Fusion 当前仅支持桌面，按实际容器处理画布和详情空间，不沿用原研究的手机适配建议。

## 证据边界

- **源码证据**：上表全部行为均从官方仓库在 WeKnora `8619bdf3c5149acc8ca51263e4d485f97da39211`、LightRAG `6702eea912b12df5ba831f58609470ca9da34cfc` 的文件推断。
- **文档证据**：WeKnora 实体关系图的 Neo4j Browser 查看方式来自其官方文档；Wiki `/graph` 的 overview/ego 接口区分见[官方 Wiki 功能文档](https://github.com/Tencent/WeKnora/blob/8619bdf3c5149acc8ca51263e4d485f97da39211/website-docs/03-features/14-wiki.md)。
- **截图或运行证据**：本次未使用官方截图作像素级比较，也未启动项目或登录实例。不能据此断言实际性能、响应式布局、键盘可用性或文档源跳转已经可用。
