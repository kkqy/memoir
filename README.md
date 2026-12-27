# 拾光 · Memoir

打开手机就能和阿禾聊家常。阿禾是 AI 陪聊，可以听讲述者说话、看照片，偶尔顺着话头问起从前。聊到的往事会慢慢积累，想读时再整理成书。本人核对后可保存为 EPUB 电子书或左侧装订的 A5 双面内页 PDF。目前供小范围试访。

[如何核对往事](docs/往事核对.md) · [技术架构与通话](docs/技术架构.md) · [Android 客户端](client/README.md) · [产品决策](docs/产品决策.md) · [家庭试访](docs/家庭试访.md)

想看怎么从聊天变成书，可以看[核对说错的年份](output/preview/核对年份.png) → [记下的往事](output/preview/核对后的往事.png) → [整理出的建议稿](output/preview/建议稿.png) → [保存到手机](output/preview/保存到手机.png)。这次用虚构对话连接本机模型和后端，从 Flutter 界面实际导出了[电子书](output/examples/我的回忆录.epub)和[双面内页](output/examples/我的回忆录.pdf)。

《放学路上》用 13 条虚构消息演示自动整理和本人改稿，可看 [EPUB](output/examples/放学路上.epub) 或 [A5 双面内页](output/examples/放学路上.pdf)。另有带插图的《去武汉的那一夜》[电子书](output/examples/去武汉的那一夜.epub)和[双面内页](output/examples/去武汉的那一夜.pdf)，正文取自[试访示例](docs/从访谈到成书.md)。

<img width="222" alt="初次见面" src="output/preview/初次聊天.png"> <img width="222" alt="聊起从前" src="output/preview/访谈.png"> <img width="222" alt="记下的往事" src="output/preview/往事.png">

<details>
<summary>查看其他手机界面与管理后台</summary>

手机界面由 Flutter 组件测试渲染。演示里的对话和书稿是虚构示例。

<img width="182" alt="登录" src="output/preview/登录.png"> <img width="182" alt="深色聊天" src="output/preview/深色聊天.png"> <img width="182" alt="语音通话" src="output/preview/通话.png"> <img width="182" alt="书稿" src="output/preview/书稿.png">

管理网页可在[手机浏览器](output/preview/后台手机版.png)或桌面浏览器使用。可查看[服务试访](output/preview/服务试访.png)、[网页邀请](output/preview/邀请.png)与[手机收到邀请](output/preview/收到邀请.png)。

![管理员邀请讲述者、查看书籍数量、暂停或恢复访问](output/preview/管理后台.png)

</details>

## 启动服务

准备 Docker 和支持可选 `env_file` 的 [Compose 2.24 或更新版本](https://docs.docker.com/compose/how-tos/environment-variables/set-environment-variables/)。把 [compose.yaml](compose.yaml) 与 [.env.example](.env.example) 放在同一目录。

```sh
cp .env.example .env
```

只需填好 `.env` 中前三项。含有 `$`、空格、`#` 的值可用单引号包住。不要把真实的 `.env` 提交到仓库。

| 必填项 | 用途 |
| --- | --- |
| `ADMIN_USERNAME` | 管理员登录名 |
| `ADMIN_PASSWORD` | 管理员登录密码 |
| `POSTGRES_PASSWORD` | 首次创建 PostgreSQL 数据库的密码，同时用于 Go 服务连接数据库 |

在放有这两个文件的目录执行下列命令。

```sh
docker compose config --quiet
docker compose pull
docker compose up -d
docker compose ps
curl -f http://127.0.0.1:8080/healthz
```

模板使用公开的 `ghcr.io/kkqy/memoir:latest` 和 `postgres:18-alpine`。后端镜像支持 Linux amd64 和 arm64。想固定版本，可以在 `.env` 里把 `MEMOIR_TAG` 设为某次[成功发布](https://github.com/kkqy/memoir/actions/workflows/publish.yml)的 `sha-短提交号`。若自行使用私有包，先按 [GHCR 访问说明](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)登录。

在源码目录也可以用同一份模板试跑本地构建。

```sh
docker build -t ghcr.io/kkqy/memoir:local .
docker pull postgres:18-alpine
MEMOIR_TAG=local docker compose up -d --pull never
```

- 默认只绑定本机 `127.0.0.1:8080`。后台在 [管理入口](http://127.0.0.1:8080/admin/)，健康检查会实际连接数据库。对外试访建议通过反向代理提供 HTTPS，在同一域名转发邀请页 `/join/` 和 `/api/` 的 HTTP 与 WebSocket 升级请求，并保留 `Host` 和 `X-Forwarded-Proto`。将 `/admin/` 限制在管理网络内。
- 唯一持久化挂载是 `./data/postgres:/var/lib/postgresql`，跟随 [PostgreSQL 18 官方镜像目录约定](https://github.com/docker-library/docs/blob/master/postgres/README.md)。书、笔记、照片和试访账户保存在此库。请备份数据库。第一次初始化后，单改环境变量不会修改数据库已有密码。
- 重启可用 `docker compose restart`。修改 `.env` 后使用 `docker compose up -d` 重建受影响的服务。退出后台或重建 Go 容器会结束管理员会话，讲述者的试访码保留。

## 配置 AI 和语音

可选变量在两个模板内都有注释。用 `.env` 时只需取消其中要用的行并填写，Compose 文件无需再改。若直接使用宿主机环境变量，可取消 `compose.yaml` 对应的可选变量注释。`BIND_ADDRESS`、`HTTP_PORT`、`MEMOIR_TAG` 由 Compose 自己读取。

| 使用方式 | 在三项必填值之外增加什么 |
| --- | --- |
| 自己记录、按原话整理往事、选照片、编辑与导出 | 无 |
| 和阿禾聊天、看图、梳理往事与写稿 | `LLM_MODEL` 与 `LLM_API_KEY`。使用兼容服务时设置 `LLM_BASE_URL`，按需指定 `LLM_PROTOCOL` |
| 听写后校对并发送 | `DASHSCOPE_API_KEY`，建议配置 `SPEECH_WS_URL` |
| 可插话的应用内通话 | 同时打开文字模型和语音服务 |

| `LLM_PROTOCOL` | 默认 `LLM_BASE_URL` | 由服务自动追加的路径 |
| --- | --- | --- |
| `openai_chat`（默认） | `https://api.openai.com/v1` | `/chat/completions` |
| `openai_responses` | `https://api.openai.com/v1` | `/responses` |
| `anthropic_messages` | `https://api.anthropic.com/v1` | `/messages` |

若文字和语音均用百炼北京地域，可参考下方片段。替换业务空间 ID、模型名和密钥。请按[百炼服务地址](https://help.aliyun.com/zh/model-studio/regions)和[兼容接口说明](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)核对所在地域。看图需要支持图像输入的模型。两项密钥即使用同一个值，也要分别填写。

```dotenv
LLM_PROTOCOL=openai_chat
LLM_BASE_URL=https://WORKSPACE_ID.cn-beijing.maas.aliyuncs.com/compatible-mode/v1
LLM_MODEL=替换成已开通的多模态模型名
LLM_API_KEY=替换成文字模型密钥
DASHSCOPE_API_KEY=替换成语音密钥
SPEECH_WS_URL=wss://WORKSPACE_ID.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime
```

“已配置”只说明设置了参数。后台的“访谈服务”可以用内置虚构样例测试转写、聊天和回话播放，体验模型能否分清两次经历。试访不会读取讲述者的资料。调用所配服务可能计费，请在所选业务空间核对权限、资费和数据处理范围。

## 走完一次试访

1. 管理员在 `/admin/` 登录，点“邀请讲述者”，填一个称呼。把生成的邀请链接私下交给本人。链接含试访码，能访问此人的所有书，生成后只展示一次。链接沿用后台当前域名，手机需要能访问它。内外网域名不同时，可用试访码和手机能访问的服务地址登录。
2. 装好 [Android 应用](client/README.md)，打开邀请，点“打开拾光”。也可以把邀请链接粘贴进拾光。点“开始聊天”，第一次会自动建书。以后打开时回到最近聊的那一本。
3. 从买菜、散步聊起就好。麦克风可先听写、改好字再发，电话可持续对话。通话中由本人先开口。照片可以只聊，长按后选“把照片放进书里”才会随书导出。
4. 长按发过的消息能改错字或校对转写。说“这段先别写”或长按选“这段不写进书”，原话仍留在聊天里。明显不合常理的说法先搁置，再提到时才核对。
5. 点右上角“更多”里的“我的回忆录”。可以看“记下的往事”，也可以直接点“整理成书”。有疑点的往事先不入稿。调整好建议稿，点“采用并保存”，再点“保存到手机”选择 EPUB 或 PDF。

聊天和通话最终转写保存在服务器上。开通 AI 后，模型会看到当前输入、最近的对话、与话题有关的旧事和本人保存的笔记。写稿使用往事和选中的素材，修订现稿还会提交现有正文。语音服务接收音频，应用不归档原声。排除一段往事只影响后续整理，已有笔记、现稿和导出的文件需单独核对。请先用虚构素材试用，向参与者说明保存和模型处理范围。

## 开发与发布

- 后端使用 Go 1.26。通过 `PGHOST`、`PGPORT`、`PGUSER`、`PGPASSWORD`、`PGDATABASE` 指定可连接的 PostgreSQL，导出 PDF 还需要 Typst 0.15.1 和 Noto Serif CJK SC。设置环境变量后在仓库根执行 `go run ./server`。直接运行 Go 时需要自行把变量传入进程，`.env` 由 Compose 加载。
- `go vet ./server`、`go test -race ./server` 检查后端。设置 `TEST_DATABASE_URL` 指向能创建 schema 的测试库后会覆盖管理员、访谈、跨账户隔离、语音和实际导出。测试使用独立 schema，模型由本机模拟。能找到 `typst` 时才运行 PDF 校验。
- [GitHub Actions](.github/workflows/publish.yml) 在拉取请求上做验证。推送至 `master`、`main`、`v*` 标签或手动触发时，验证通过后使用 `GITHUB_TOKEN` 发布 Linux amd64 和 arm64 镜像。默认分支更新 `latest`，另有 `sha-短提交号` 和对应的版本标签。首次发布需仓库允许 Actions 写入 Packages，详见[官方发布说明](https://docs.github.com/en/actions/tutorials/publish-packages/publish-docker-images)。
- 工作流先在本次构建的镜像上[试访成书](.github/check-book.py)，发布后再按提交号拉取镜像复验。临时数据库只写入虚构资料。检查会通过管理后台生成试访码，核对改口、略过后的书稿，并从 EPUB 和 PDF 中读取中文正文。测试不调用收费模型。
- 模板默认指向本项目。派生仓库要将 `compose.yaml` 的镜像仓库路径改成对应的 GHCR 包，发布任务自动使用运行工作流的仓库名。
