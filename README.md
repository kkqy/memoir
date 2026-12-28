# 拾光 · Memoir

打开手机就能和阿禾聊家常。阿禾是 AI 陪聊，可以听讲述者说话、看照片，偶尔顺着话头问起从前。每位讲述者有一份随聊天更新的记忆文档，同一件事分几次讲也能整理在一起，想读时再整理成书。本人核对后可保存为 EPUB 电子书或左侧装订的 A5 双面内页 PDF。目前供小范围试访。

[如何核对往事](docs/往事核对.md) · [技术架构与通话](docs/技术架构.md) · [Android 客户端](client/README.md) · [产品决策](docs/产品决策.md) · [家庭试访](docs/家庭试访.md)

想看怎么从聊天变成书，可以看[核对说错的年份](output/preview/核对年份.png) → [记下的往事](output/preview/核对后的往事.png) → [整理出的建议稿](output/preview/建议稿.png) → [保存到手机](output/preview/保存到手机.png)。这次用虚构对话连接本机模型和后端，从 Flutter 界面实际导出了[电子书](output/examples/我的回忆录.epub)和[双面内页](output/examples/我的回忆录.pdf)。

《放学路上》用 13 条虚构消息演示自动整理和本人改稿，可看 [EPUB](output/examples/放学路上.epub) 或 [A5 双面内页](output/examples/放学路上.pdf)。另有带插图的《去武汉的那一夜》[电子书](output/examples/去武汉的那一夜.epub)和[双面内页](output/examples/去武汉的那一夜.pdf)，正文取自[试访示例](docs/从访谈到成书.md)。

<img width="222" alt="初次见面" src="output/preview/初次聊天.png"> <img width="222" alt="聊起从前" src="output/preview/访谈.png"> <img width="222" alt="记下的往事" src="output/preview/记忆文档.png">

<details>
<summary>查看其他手机界面与管理后台</summary>

手机界面由 Flutter 组件测试渲染。演示里的对话和书稿是虚构示例。

<img width="182" alt="登录" src="output/preview/登录.png"> <img width="182" alt="深色聊天" src="output/preview/深色聊天.png"> <img width="182" alt="语音通话" src="output/preview/通话.png"> <img width="182" alt="书稿" src="output/preview/书稿.png">

管理网页可在[手机浏览器](output/preview/后台手机版.png)或桌面浏览器使用。可查看[调整配置](output/preview/访谈服务配置.png)、[编辑提示词](output/preview/提示词.png)、[服务试访](output/preview/服务试访.png)、[网页邀请](output/preview/邀请.png)与[手机收到邀请](output/preview/收到邀请.png)。

![管理员查看讲述者的素材、往事和书稿进度](output/preview/管理后台.png)

</details>

## 启动服务

准备 Docker 和 Docker Compose，把 [compose.yaml](compose.yaml) 与 [.env.example](.env.example) 放在同一目录。

```sh
cp .env.example .env
```

只需填好 `.env` 中前三项。另有三个可选项，分别用 `MEMOIR_TAG` 选择镜像版本、`BIND_ADDRESS` 指定监听地址、`HTTP_PORT` 指定宿主机端口。含有 `$`、空格、`#` 的值可用单引号包住。不要把真实的 `.env` 提交到仓库。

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
- 唯一持久化挂载是 `./data/postgres:/var/lib/postgresql`，跟随 [PostgreSQL 18 官方镜像目录约定](https://github.com/docker-library/docs/blob/master/postgres/README.md)。数据库保存书稿、照片、试访账户和后台保存的服务配置。模型密钥以明文存在库中，请限制数据库及备份的访问权限。第一次初始化后，单改环境变量不会修改数据库已有密码。
- 重启可用 `docker compose restart`。修改 `.env` 后使用 `docker compose up -d` 重建受影响的服务。退出后台或重建 Go 容器会结束管理员会话，讲述者的试访码保留。

## 查看回忆录进度

登录 `/admin/` 后，在[试访管理](output/preview/管理后台.png)首页查看全站进度。点[全站汇总](output/preview/全站汇总.png)查看文字、语音、照片各有多少。每位讲述者有一本回忆录。点称呼旁边的[看进度](output/preview/讲述者进度.png)，可以看到最近一次讲述、近 7 天新增的素材、本人已选素材、记忆整理进度和书稿字数。[手机浏览器](output/preview/讲述者进度手机版.png)也能查看。

| 页面上的数字 | 计算方式 |
| --- | --- |
| 聊天记录 | 已保存的本人消息和阿禾回复之和 |
| 收到素材 | 本人发来的文字、语音转写和照片。一次发图连同图注算一条，改错字不会增加数量 |
| 记下的往事 | 同一话题的多条讲述可以整理为一段。详情另列原话条数、阿禾已整理条数和本人确认条数。待核对的单列，重复、被更正的旧说法和已移出的内容不计入 |
| 已有书稿 | 已保存非空正文的回忆录。字数不含空白，自动创建的空书不计入已有书稿 |

进度来自已有记录，页面打开时每 30 秒自动更新，也可点右上角刷新。搜索和筛选只改变名单。后台不展示书名、聊天原文、照片和书稿内容。讲述者自己可以在手机聊天页点 **更多 → 我的回忆录 → 记下的往事** 阅读和核对。

## 聊天时怎样整理记忆

启用文字模型后，阿禾在一次请求里接话并整理本轮新增的事实。同一话题沿用先前的名称，接着写下一句。日常问候和询问已讲过的事不需要另存为往事。手机上的 **更多 → 我的回忆录 → 记下的往事** 会显示[整理后的段落](output/preview/记忆文档.png)。点[查看原话](output/preview/展开原话.png)，就能逐条核对、更正或移出。没有启用模型或没得到合适的摘要时，已记下的往事仍能查看原话。

例如先说“十六岁进了红星纺织厂”，过几天再说“我就管三台织布机，刚上班那几天老断线”。如果阿禾沿用了同一话题，手机上就会看到一段话，展开后能看见两次讲述。试访中可检查话题分组和细节是否准确。成书仍取本人可用的讲述和选中的素材。自动整理不会覆盖本人笔记或已保存的书稿。

后端按讲述顺序把新增的内容放在记忆文档末尾，固定的提示词和已有记忆尽量保持原样，便于模型复用相同的输入前缀。长文档会选取一部分供本轮聊天使用。具体范围和本机实测见[记忆文档与缓存](docs/技术架构.md#记忆文档与缓存)。

## 配置 AI 和语音

登录管理后台，打开 **访谈服务 → 调整配置**，填写要用的服务，再点“保存配置”。可查看[桌面版](output/preview/访谈服务配置.png)和[手机版](output/preview/访谈服务配置手机版.png)。新消息、写稿、试访和新接通的电话立即用新设置，已经接通的电话沿用原来的设置直到挂断。切换模型无需重启容器或重打 APK。

| 使用方式 | 在管理后台填写什么 |
| --- | --- |
| 自己记录、按原话整理往事、选照片、编辑与导出 | 无 |
| 和阿禾聊天、看图、梳理往事与写稿 | 在“文字与图片”中选择协议，使用兼容服务时填写服务地址。填入密钥后点“获取模型”，搜索并选择。看图要选支持图片输入的模型 |
| 听写后校对并发送 | 在“语音服务”中填写百炼密钥，确认服务地址与密钥所在地域匹配 |
| 可插话的应用内通话 | 同时打开文字模型和语音服务 |

| 接口协议 | 留空时使用的服务地址 | 由服务自动追加的路径 |
| --- | --- | --- |
| OpenAI Chat Completions（默认） | `https://api.openai.com/v1` | `/chat/completions` |
| OpenAI Responses | `https://api.openai.com/v1` | `/responses` |

**获取模型** 使用表单里的协议、地址和密钥，保存前就可以[搜索模型](output/preview/获取模型.png)。密钥已保存时，地址同源就能留空沿用。列表由服务商提供，可能包含不支持对话的模型。兼容接口不提供列表时，仍可手填模型名称。选好后点“保存配置”才会切换。

**思考等级** 默认跟随模型，不附加思考参数。建议先试默认值。如果模型支持，再试“中等”，比较接话是否自然、等待时间是否合适。设置也用于看图、写稿和通话。具体档位取决于模型和服务商，部分[百炼兼容模型](https://help.aliyun.com/zh/model-studio/deep-thinking)使用不同的思考参数。如果试访失败，可先改回默认值。

语音识别默认使用 `qwen3-asr-flash-realtime`，合成使用 `qwen3-tts-flash-realtime`，音色为 `Cherry`。断句停顿默认 1200 毫秒，可调到 200 至 6000 毫秒。讲述者常停下来想事情时，可以适当调大。

若使用百炼北京地域，文字选 OpenAI Chat Completions，地址示例为 `https://WORKSPACE_ID.cn-beijing.maas.aliyuncs.com/compatible-mode/v1`，语音地址示例为 `wss://WORKSPACE_ID.cn-beijing.maas.aliyuncs.com/api-ws/v1/realtime`。替换业务空间 ID，并按[百炼服务地址](https://help.aliyun.com/zh/model-studio/regions)和[兼容接口说明](https://help.aliyun.com/zh/model-studio/compatibility-of-openai-with-dashscope)核对地域。两项密钥即使用同一个值，也要分别填写。

已保存的密钥不会回填。留空沿用已有密钥，换服务域名、端口或传输协议时需要重新填写。勾选“清除密钥并停用”再保存即可关闭对应服务。停用其中任一项会关闭新的实时通话。

### 调整阿禾的聊天和写作风格

在 **访谈服务 → 提示词** 打开[编辑页](output/preview/提示词.png)。从左侧选择场景，[手机版](output/preview/提示词手机版.png)使用下拉框。每个场景都有独立的“自定义提示词”开关。

- **默认关闭**　编辑框只读，显示当前版本的内置提示词。保存其他场景时不会把这段文字存进数据库。升级后自动使用新版。
- **[开启自定义](output/preview/自定义提示词.png)**　可以直接在原文上修改。保存后固定使用编辑框里的文字，升级时也会保留。自定义内容不能为空。
- **切回默认**　关闭开关即可预览内置提示词。保存前重新打开，刚才的修改还在。关闭并保存后会清除这一项的自定义内容。

改好后点一次“保存提示词”。设置全站共用，对新消息、新通话和下一次整理生效，正在进行的通话、已有聊天和书稿保持原样。

| 想调整什么 | 编辑哪一项 |
| --- | --- |
| 称呼、语气、回答长短 | 聊天风格。文字、照片和通话都使用这一项 |
| 每次怎样整理新讲的往事、归到哪个话题 | [整理记忆](output/preview/整理记忆提示词.png)。随聊天自动执行 |
| 怎样聊眼前的事，和以前的经历有联系时怎么接话 | 聊家常 |
| 刚开了个头时怎么引导，讲到细节时怎么接话 | 聊往事 |
| 怎么利用笔记分清以前讲过的几件事 | 接着上次聊 |
| 怎么根据图注和画面开口 | 聊照片 |
| 手动选中素材后怎样摘录原话 | 整理笔记。本人采用后才更新笔记 |
| 书稿的口吻和组织方式 | 撰写书稿。修订时也会用到 |
| 修改现稿时还要遵循哪些要求 | 修订书稿。会附上现稿和本人这次的修改要求 |

默认先听对方讲。比如对方刚说到进厂，阿禾可以顺口问一句。等对方讲起三台织布机轮流断线，就让他把这件事讲下去。本人说“随便聊聊”时，阿禾会参考最近两轮的意愿。想让阿禾带个话头，可以直接说“你问我点什么吧”。[看一组试访对照](docs/往事核对.md#同一段话试两次)。

系统会自动附上对话或素材，明确停聊、略过和时间核对仍由后端处理。提示词只写通用要求，不要填入个人资料或密钥。

回到 **访谈服务 → 样例试访**，选[“聊家常”](output/preview/服务试访.png)听听阿禾怎么聊做面条，选[“聊往事”](output/preview/整理记忆试访.png)看看阿禾刚问过一句后怎样接话、记下了什么。[手机上也能试](output/preview/服务试访手机版.png)。选“接着上次聊”可以检查模型能否区分两次去武汉的经历，配置语音后还可试转写和播放。点“开始试访”才会调用服务，使用虚构样例，不读取讲述者资料。调用所配服务可能计费，请在所选业务空间核对权限、资费和数据处理范围。

### 已经部署过的实例

保留原数据目录和管理员、数据库凭据，使用新版 [compose.yaml](compose.yaml)。如有自定义端口或挂载路径，请保留原值。若设置了固定的 `MEMOIR_TAG`，请先更新版本。

```sh
docker compose pull memoir
docker compose up -d --no-deps memoir
```

文字、图片和语音服务只使用管理后台保存的设置。已保存的 Chat Completions、Responses 和语音配置继续生效。若从未在后台保存过，或原来的文字服务使用其他协议，请在“访谈服务 → 调整配置”中选择协议，填写服务地址、密钥并获取模型，保存后开始试访。确认服务可用后，可从 `.env` 删除模型和语音参数。

升级后，已有自定义提示词的场景会自动打开开关。希望跟随新版本时，在 **访谈服务 → 提示词** 里关闭相应场景的开关，再点“保存提示词”。如果升级前已经打开后台页面，请先刷新。

阅读整理后的往事需要 Android 0.3.0 和新版服务端。升级后从新消息开始增量整理，以前已记下的原话可供续聊，系统不会自动重跑历史访谈。[“更多”菜单](output/preview/聊天菜单.png)只保留“我的回忆录”和“退出登录”。聊天页会自动显示或收起语音和通话入口，设置变化不会清空正在输入的消息。

## 走完一次试访

1. 管理员在 `/admin/` 登录，点“邀请讲述者”，填一个称呼。生成邀请时会同时建立这位讲述者的回忆录。把邀请链接私下交给本人。链接含试访码，能访问本人的聊天、照片和书稿，生成后只展示一次。链接沿用后台当前域名，手机需要能访问它。内外网域名不同时，可用试访码和手机能访问的服务地址登录。
2. 装好 [Android 应用](client/README.md)，打开邀请，点“打开拾光”。也可以把邀请链接粘贴进拾光。点“开始聊天”，以后每次都接着同一本聊。需要改书名时，点“更多 → 我的回忆录 → 书稿选项 → 修改书名”。
3. 从买菜、散步聊起就好。麦克风可先听写、改好字再发，电话可持续对话。通话中由本人先开口。照片可以只聊，长按后选“把照片放进书里”才会随书导出。
4. 长按发过的消息能改错字或校对转写。说“这段先别写”或长按选“这段不写进书”，原话仍留在聊天里。明显不合常理的说法先搁置，再提到时才核对。
5. 点右上角“更多”里的“我的回忆录”。可以看“记下的往事”，也可以直接点“整理成书”。有疑点的往事先不入稿。调整好建议稿，点“采用并保存”，再点“保存到手机”选择 EPUB 或 PDF。

聊天和通话最终转写保存在服务器上。开通 AI 后，模型会看到本人的记忆文档或其中的相关部分、本人保存的笔记、此前四条记录中仍可用的对话和当前输入。照片只在当前看图时随聊天发送。写稿使用往事和选中的素材，修订现稿还会提交现有正文。语音服务接收音频，应用不归档原声。排除一段往事只影响后续整理，已有笔记、现稿和导出的文件需单独核对。请先用虚构素材试用，向参与者说明保存和模型处理范围。

## 开发与发布

- 后端使用 Go 1.26。通过 `PGHOST`、`PGPORT`、`PGUSER`、`PGPASSWORD`、`PGDATABASE` 指定可连接的 PostgreSQL，导出 PDF 还需要 Typst 0.15.1 和 Noto Serif CJK SC。设置环境变量后在仓库根执行 `go run ./server`。直接运行 Go 时需要自行把变量传入进程，`.env` 由 Compose 加载。
- `go vet ./server`、`go test -race ./server` 检查后端。设置 `TEST_DATABASE_URL` 指向能创建 schema 的测试库后会覆盖管理员、访谈、跨账户隔离、语音和实际导出。测试使用独立 schema，模型由本机模拟。能找到 `typst` 时才运行 PDF 校验。
- [GitHub Actions](.github/workflows/publish.yml) 只构建和发布镜像。推送至 `master`、`main`、`v*` 标签或手动触发时，使用 `GITHUB_TOKEN` 发布 Linux amd64 和 arm64 镜像。默认分支更新 `latest`，另有 `sha-短提交号` 和对应的版本标签。首次发布需仓库允许 Actions 写入 Packages，详见[官方发布说明](https://docs.github.com/en/actions/tutorials/publish-packages/publish-docker-images)。
- [试访成书脚本](scripts/check-book.py) 可在本机的临时试访实例手动运行。它会创建虚构讲述者和书稿，并从 EPUB 和 PDF 中读取正文。请勿对正式数据库运行。
- 模板默认指向本项目。派生仓库要将 `compose.yaml` 的镜像仓库路径改成对应的 GHCR 包，发布任务自动使用运行工作流的仓库名。
