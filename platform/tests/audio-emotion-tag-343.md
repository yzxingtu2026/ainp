# #343 语音情绪标签轻量提示验收

## 范围

平台对供应商内联情绪/富语言标签只做提示，不解析、不校验、不映射、不建统一枚举；`text`/`prompt` 原样透传。标签表由当前协议决定，情感/风格优先走 `instruction`。

## 编码自检

在 `platform/` 运行（Go 自动工具链）：

```sh
go test ./tests -run 'TestAudioEmotionTag|TestAudioInstruction|TestAssistantAudio|TestWorkflowAudio' -count=1 -v
go test ./... -count=1
go build ./...
```

在 `frontend/` 运行（Node 22、pnpm 10.5）：

```sh
pnpm install --frozen-lockfile && pnpm typecheck
```

离线测试断言：

- 参数投影对 `bailian_tts` / `bailian_qwen_audio_tts` speech 的 `text`、`ark_audio` speech 的 `text` 与 audio 的 `prompt` 携带对应供应商标签文档链接与示例。
- 内置助手 `builtin:speech.synthesize` / `builtin:audio.generate` 的 Schema 与描述包含标签表链接、示例和「原样透传、平台不解析」说明。
- 含 `[excited]`、`[laughing]` 等标签的 `text`/`prompt` 在百炼新旧协议与方舟 speech/audio 四条路由上逐字节原样到达 wire payload，平台不改写。
- 不存在标签解析/校验代码路径；标签仅作为普通文本。

## 审查负责的环境验收

文档链接为静态说明，无需真实供应商即可验证「按协议挂链接」和「原样透传」。真实供应商听感与标签是否生效属供应商行为，非本期平台验收前置：如需实测，沿用 `AINP_TEST_VIDEO_BAILIAN_*` / `AINP_TEST_VIDEO_ARK_*`，确认返回音频可播放，记录脱敏 Invocation/附件 ID，不记录文本正文。缺配置显示 SKIP，不计通过。

## 升级与回退

无数据库迁移、环境变量或索引变更。回退即回滚应用；已生成的音频附件与计量不受影响。
