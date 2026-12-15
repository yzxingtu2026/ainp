# 用一只杯子生成三段剪辑素材

[下载工作流图](../../platform/tests/testdata/workflow/product/graph.json) · [三条分镜](../../platform/tests/testdata/workflow/product/shots.json) · [正面图](../../platform/tests/testdata/workflow/product/product.png) · [细节图](../../platform/tests/testdata/workflow/product/detail.png) · [输出样例](../../platform/tests/testdata/workflow/product/result.json) · [验收记录](./workflow-product-acceptance.md)

| 晨光 · 推近 · 4 秒 | 纹样 · 平移 · 5 秒 | 暮色 · 拉远 · 6 秒 |
| --- | --- | --- |
| ![晨光首帧](../../platform/tests/testdata/workflow/product/frame-1.png) | ![杯身特写](../../platform/tests/testdata/workflow/product/frame-2.png) | ![暮色首帧](../../platform/tests/testdata/workflow/product/frame-3.png) |
| [片段 1](../../platform/tests/testdata/workflow/product/clip-1.mp4) | [片段 2](../../platform/tests/testdata/workflow/product/clip-2.mp4) | [片段 3](../../platform/tests/testdata/workflow/product/clip-3.mp4) |

示例图和视频由本地绘图及编码脚本合成。要先看完整编排且不产生模型费用，在 `platform/` 执行 `go test ./tests -run '^TestWorkflowProductStory$' -count=1 -v`。该测试直接使用仓库中的媒体文件，无需数据库、模型账号或 Python。

**费用提醒**　图中两个生成节点均已显式设置 `waive_confirmation: true`。导入只创建草稿。连接真实模型后，试运行、调试迭代节点、正式运行每次都可能产生 3 次生图和 3 次视频提交。只有另获明确付费授权后才能执行。测试里的模型替身仅在测试进程中注入，普通工作区中的同名 Alias 可能指向付费模型。

## 导入并配置

1. 在已启用工作流调度、附件存储和独立 Worker 的测试租户使用有权创建、编辑、发布、运行和查看历史的账号。创建者和触发者都需要素材访问权和模型别名权限 `ai.alias_list`。先在模型目录核实能力，上传或复用上面的两张 PNG。
2. 在仓库根目录生成创建请求体。缺省编码 `product-story` 已存在时换一个新编码。用工作区已认证的 API 客户端向 `POST /api/v1/workflows/create` 发送下列命令的 JSON 输出，设置 `Content-Type: application/json` 和本次创建独有的 `Idempotency-Key`。仅重试同一次创建时复用该键。图文件放在 `graph_json` 字段，不能把整个请求体粘入运行输入。

   ```sh
   jq '{code:"product-story",name:"商品分镜",enabled:true,graph_json:.}' \
     platform/tests/testdata/workflow/product/graph.json
   ```

3. 进入「AI 中心 → 工作流」，打开「商品分镜」。在迭代体内将「绘制商品首帧」的 `image-b` 换成本租户已授权的图片 Alias。它需支持图生图、两张有序参考图、显式关闭水印，单次输出 1 张。测试目录使用兼容协议的方舟图像档位。视频 Alias 来自每条分镜的 `video_model`，测试值 `ark` 对应支持首帧、4/5/6 秒、关闭水印与音频的方舟档位。两个别名均为测试示例。若换百炼 wan2.7-i2v，须在视频节点清除 `generate_audio`，保留未指定比例，并按新目录重新校验。此变体需单独验收。
4. 检查两个节点的费用授权、模型和输入，保存草稿并刷新核对。无法选择别名或显示冲突时，先检查授权、Deployment 能力与协议支持的参数。不要把密钥、供应商任务、外部地址或附件 ID 填进图。

## 填表与运行

在运行输入的根对象切到 JSON 模式，粘贴 **shots.json 的整个对象**。按工作区实际情况替换三处 `video_model`，再切回结构化模式。此时缺少图片，表单应阻止运行。依次展开分镜，在「商品正面图，可追加细节图」中用附件选择器补齐。第 1、3 条只选同一张正面图，第 2 条先选同一张正面图，再选细节图。等待上传完成，核对缩略图顺序。引用和版本由选择器生成。

| 模式 | 操作 | 核对位置 |
| --- | --- | --- |
| 草稿试运行 | 发布前，在画布试运行中按上面填表并启动 | 来源为草稿，检查迭代三轮与结束输出 |
| 单节点调试 | 在主图选「按分镜顺序生成」→ 节点调试，填写同一运行输入，无需伪造上游 | 目标是整个 `loop`，实际执行三轮，读 `output_json.loop.clips`。不会执行结束节点 |
| 正式运行 | 发布通过后保持启用，在运行历史的手动运行表单重新填入同样的素材和分镜 | 来源为手动，检查发布版本、三条视频记录与 `output_json.clips` |

主图以 `$input/shots` 驱动迭代。每轮用 `$item/photos` 展开全部图片，`$item/scene` 写入图片和视频提示词，`$item/camera` 写入视频第二行，`$item/duration` 整值映射为整数。视频首帧只读本轮直接前驱 `$nodes/draw/media`。商品图上传一次、各轮选择同一版本即可，循环体不能直接引用主图输入或触发器。不要将一组参考图误当作要生成的图片张数。

## 交付与异常处理

- 正式运行成功后按下标取 `clips[i]`、`frames[i]` 和 `durations[i]`，分别为视频、生成首帧和可得的实测秒数。真实供应商结果可能有偏差，缺失值保留为空。按数组顺序交给剪辑，不按任务完成时间排序。本图不拼接、不配音。
- 在历史中展开每轮视频节点，核对提示词、首帧版本和已发生阶段，点视频预览。通过「复制原文件链接」或将该项的 `attachment_id`、`revision` 交给 `POST /api/v1/workflows/media_resolve` 获取短期 `data.url`。下载原文件的 SHA-256 应等于版本。视频的供应商 `original_url` 为空。过期后重新鉴权，撤权后不得重新签发。链接不能写入图、日志、工单或截图。
- 故障按 `item_index`（从 0 开始）定位。图在失败轮停止。若结果未知，先用 Run、父节点运行、视频节点运行和 Invocation [核对任务](../development/workflow.md#视频任务关联与异常核对)。不要新建 Run 来探测进度，新 Run 可能再次收费。
- 可选脚本来源见 [Agent 示例图](../../platform/tests/testdata/workflow/agent-storyboard.json) 和 [脚本示例](../../platform/tests/testdata/workflow/agent-scenes.json)。使用结构化输出时审核三条 `scenes`，将 `image_prompt`、`video_prompt`、`duration` 分别映射到画面、运镜、秒数，补上已授权的视频别名和选择器图片。不要让 Agent 编造素材引用。主验收固定使用 shots.json。
