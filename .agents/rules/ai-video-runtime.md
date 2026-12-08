# AI Video Runtime 硬约束

- 业务和下游只通过 `framework/aimodelruntime.VideoRuntime`、模型 Alias 和 Host 注入调用视频能力；禁止直连供应商或保存凭证。
- 视频请求只表达公共意图。供应商私有任务开关留在 adapter；未知协议与不支持的显式参数 fail-closed。
- Adapter 的 `Poll` 只查询一次；运行时执行层持有轮询间隔与租户超时设置。视频任务超时默认 900 秒、范围 60–3600 秒。
- `mode=video` Invocation 终态与 finished 事件同事务；Token 和视频秒数分别计量。日志、事件与 Invocation 不得保存原始响应或视频产物。
- 视频字节仅用于生成附件；模型上下文只放附件引用与文本，不放视频字节、base64、URL 或首帧缩略图。
- 测试统一放在 `platform/tests`。详规见 `docs/development/ai-video-runtime.md`。
