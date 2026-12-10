---
menu_id: ai.runners
version: 1.0.0
locale: zh-CN
use_cases:
  - 查看节点在线状态
  - 吊销节点凭据
permission_refs:
  - operations.runner_list
---
# AI运行器

## 查看节点在线状态
核对节点名称、最后心跳、容量和协议版本。超过心跳期限的节点会显示离线，收到新心跳后恢复在线。

## 吊销节点凭据
有配置权限的管理员可在「凭据」中吊销密钥。吊销立即使关联节点离线。强制下线会停用指定节点，重新接入须使用新凭据。
