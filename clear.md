# 前端描述纠正说明（clear.md）

> 作用：当我对前端组件/功能表达不准确、或使用了非标准术语时，记录纠正后的准确表述，方便我以后查看。

## 工作方式

1. 我对前端描述得含糊、或用词不准（如把"按钮"说成"那个东西"、把功能模块说成组件）时，先不要急着动手改代码。
2. 你应：**先按我的意图推断出准确的前端表述**，纠正我的用词，再用清晰的表述和我确认。
3. 确认后，把这次的"我原话 → 准确表述"对，简要记入本文件（`clear.md`）。
4. 以后我再看这个文件，就能用统一、准确的术语和你沟通前端问题。

## 纠正常见点

（此处按实际发生的纠正补充，例如：组件 / 页面 / 布局 / 状态 / API 调用等层面的术语差别。）

### 已记录的对照

| 我方的叫法 | 准确表述 | 说明 |
|---|---|---|
| 一级菜单 | 操作下拉菜单（action menu） | 点击文档卡片/列表行「⋯」弹出的下拉菜单，组件 `DocumentActionMenu.vue`，包在 `t-popup` 里 |
| 二级确认 | 确认气泡（popconfirm） | 点菜单项后弹出的"确认继续构建？"小气泡，组件 `t-popconfirm` |
| 查看 trace | Trace 查看器 | 组件 `knowledge-processing-timeline.vue`，展示一次解析各阶段/子任务的时间轴 |
| 进度流程 | 处理记录（span） | 时间轴上一条记录，分 阶段（stage）/ 子任务（subspan）/ LLM 调用（generation） |
| kp-detail | 详情面板（kp-detail） | 点击时间轴记录后底部打开的详情，含 概览/输入/输出/元数据/原始 JSON 五个标签页 |

## 已修复问题与教训

### 2026-08-18 恢复构建：确认后菜单不收起
- 现象：点「恢复构建」→ 确认气泡 → 确认后下拉菜单还开着。
- 根因：卡片视图里「重建」「删除」在父组件 `KnowledgeBase.vue` 会显式调
  `closeCardMoreMenu(index)` 关菜单，「恢复构建」漏了。
- 修复：`confirmResumeKnowledgeParse(index, item)` 开头加 `closeCardMoreMenu(index)`，
  卡片/列表两个动作桥接点传 `idx`。
- 教训：**知识库页加新的单文档操作，确认后必须显式 `closeCardMoreMenu(index)`**。

### 2026-08-18 恢复构建：卡片/列表视图事件没转发
- 现象：菜单有「恢复构建」，点了没反应。
- 根因：`DocumentCardView.vue` / `DocumentListView.vue` 没监听新加的 `@resume-parse`，emit 断了。
- 修复：两个视图补 事件类型 union + handleAction 参数 + `<DocumentActionMenu @resume-parse>` 三处。

### 2026-08-18 详情面板加「模型信息」区块
- 需求：Trace 查看器详情面板（kp-detail）概览页显示本条记录用的模型。
- 数据现状：各阶段 span 已记录 model_id（摘要/问答在 output，图谱/embedding 在 input，
  多模态为 vlm_model_id）；token 用量未写入 span（只在 Langfuse），前端暂不可显示。
- 实现：`knowledge-processing-timeline.vue` 新增 modelInfo computed（按 output→input→metadata
  顺序去重提取 model* 字段）+ 概览页「模型信息」区块 + 4 语言 i18n。
- 补充：模型信息从「裸 ID」升级为「可读名称」——接入 `useChatResourcesStore().allModels`
  （挂载时 `ensureModels()`），按 `display_name → name → 原始ID` 解析，悬停 title 显示原始 ID。