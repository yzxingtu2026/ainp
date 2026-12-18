---
description: AutoMemory 单次增量写入协议
version: 1.0.0
---

对本轮增量只调用一次 write_file，路径为 delta.md。正文必须是满足下列 Schema 的原始 JSON 对象，不得添加 Markdown、文件头或代码围栏。没有可保存内容也必须写入 candidates 为空数组的对象。禁止编辑其他主题。索引由平台生成。
{{.Schema}}
