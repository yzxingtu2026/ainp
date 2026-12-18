# Eino 切换后的开发期数据重置

Issue #16 确认所有业务系统仍处开发期。升级已有数据库时，`0074_reset_ai_conversation_memory.sql` 在迁移事务中清空旧会话、消息、Run、事件、Eino checkpoint、上下文压缩快照和长期记忆数据，删除旧流表、消息中的 `stream_id` 列及已废弃的租户预算设置。历史迁移文件保持原样，以免破坏已执行版本的 checksum。

新安装先由当前 `AutoMigrate` 创建 Schema，再 baseline 全部内置迁移；当前模型不注册旧流表。因此新安装不会创建这些表，也无需执行历史建表 SQL。升级已有环境通过 `ainp-migrate up` 执行 0074。

再次清理开发环境时，先停止 API、Worker 等会写入这些表的服务并备份数据库，再用 PostgreSQL 客户端环境变量指定目标数据库：

```bash
python scripts/reset_ai_dev_data.py
PGHOST=localhost PGDATABASE=ainp_dev PGUSER=ainp python scripts/reset_ai_dev_data.py --execute
```

脚本仅使用 Python 标准库，通过跨平台的 `psql` 执行与 0074 相同的 SQL（0111 已归档并移除的批次表除外），并开启单一事务和错误即停止。重复执行不会重新创建旧表。`TRUNCATE ... CASCADE` 还会清除引用上述数据的临时工具作用域及调用记录；Agent 定义、知识库和其他业务表不在显式重置集合内。此操作仅用于确认可以丢弃存量数据的开发环境。
