# gt 能力不足时：自行探测 + REST API 兜底

gt 未覆盖或参数不确定时，**不要凭记忆猜命令**，按以下顺序探测。

## 1. 查子命令帮助（最权威，随本机 gt 版本走）

```bash
gt --help                    # 顶层命令总览
gt <命令> -h                 # 例：gt pr -h 列出全部子命令
gt <命令> <子命令> -h        # 例：gt pr merge -h
gt help environment          # 全局参数与环境变量
gt help formatting           # --json / --jq / --csv / --template 输出
gt help exit-codes           # 退出码含义
```

> 注意：子命令帮助要**直接跑** `gt <命令> <子命令> -h`；把多级命令塞进 shell 变量循环里（如 `for c in "pr merge"; do gt $c -h; done`）常退回顶层帮助，得不到子命令参数。

## 2. 用 `gt api` 直接打 Gitea REST API

带鉴权，自动补 `/api/v1/` 前缀，支持 `{owner}`/`{repo}`/`{branch}` 占位符按当前仓库上下文替换：

```bash
gt api 'repos/{owner}/{repo}'                          # GET（默认方法）
gt api 'repos/{owner}/{repo}/issues?state=open'        # 带 query 要加引号防 shell 展开
gt api 'repos/{owner}/{repo}/issues' -f title='x' -f body='y'   # 有字段时默认 POST
gt api -X PATCH 'repos/{owner}/{repo}/issues/5' -F state='"closed"'
gt api -X DELETE 'repos/{owner}/{repo}/labels/3'
gt api 'repos/{owner}/{repo}/pulls/7' --output-file saved.json  # 响应体写文件
gt api user --jq .login                                # 内置 jq 过滤，无需安装 jq
gt api 'user/repos' --paginate --jq '.[].full_name'    # 翻页；--slurp 合并为一个 JSON 数组
```

参数：

```
-X, --method <GET|POST|PUT|PATCH|DELETE>   HTTP 方法（有 body 时默认 POST）
-f, --raw-field key=value                  字符串字段（可多次）；GET/HEAD 时作 query 参数
-F, --field key=value                      类型化字段：true/false/null/数字/数组/对象按 JSON；
                                           @FILE 读文件、@- 读 stdin；其余非 GET 时作 JSON body
--input file                               从文件读请求体（- 为 stdin）
-H, --header name:value                    自定义请求头（可多次）
-i, --include                              状态码与响应头打到 stderr
--output-file file                         完整响应写新文件
--paginate                                 跟随下一页链接，逐页输出
--slurp                                    与 --paginate 同用，各页合并为一个 JSON 数组（不能与 --jq 同用）
--max-pages int                            --paginate 最多页数（默认 1000）
-q, --jq expression                        jq 过滤每个 JSON 响应（字符串结果不带引号）
--dry-run                                  只打印将发送的写请求，不真正发送
--silent / --verbose                       不打印响应体 / 打印请求与响应状态头到 stderr
--host, --user, -R/--repo, --remote        指定实例 / 账号 / 仓库 / remote
```

> 非 2xx 响应会先打印响应体再以该 HTTP 状态失败。`GITEA_CLI_ERROR_FORMAT=json` 时失败输出一行 JSON（含 code/kind/message/status），便于脚本判定。

## 3. 实例自带的 API 文档（完整 API 以 Swagger 为准）

Gitea REST API 全量端点与参数有两个入口，均在实例根路径下：

```
https://gitea.yzxingtu.cn/api/swagger        # 交互式 Swagger UI（人看）
https://gitea.yzxingtu.cn/swagger.v1.json    # 机器可读 Swagger 2.0 规范（Agent 查这个）
```

`swagger.v1.json` 是全量权威来源（basePath `/api/v1`，含数百个端点；`info.version` 即实例 Gitea 版本，公司实例当前为 28.3.2）。**要查完整 API 接口，直接拉取并检索它**，不要凭记忆列端点：

```bash
# 拉取并缓存（文件较大，建议存 /tmp 复用；内网走 --noproxy 避免代理拦截）
curl -sk --noproxy '*' 'https://gitea.yzxingtu.cn/swagger.v1.json' -o /tmp/gitea-swagger.json

# 按关键词列出匹配端点（方法 + 路径 + 摘要）
python3 -c "
import json
d=json.load(open('/tmp/gitea-swagger.json'))
kw='milestone'   # 换成要查的关键词
for p,ops in d['paths'].items():
    for m,op in ops.items():
        if kw in p.lower() or kw in op.get('summary','').lower():
            print(m.upper(), p, '-', op.get('summary',''))
"

# 查某个端点的参数与请求体模型
python3 -c "
import json
d=json.load(open('/tmp/gitea-swagger.json'))
print(json.dumps(d['paths']['/repos/{owner}/{repo}/issues'], ensure_ascii=False, indent=2))
"
```

模型（请求体/响应字段）在 JSON 的 `definitions` 段，例如 `Issue`、`CreateIssueOption`、`PullRequest`。查到端点后用 `gt api`（见上节）带鉴权调用。

## 探测到新用法后

若属通用约定，回写到本技能 `references/`（遵循「文档归位」原则）。