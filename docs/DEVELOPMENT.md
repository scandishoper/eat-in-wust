# 本地开发手册

## 准备环境

- 客户端使用原生 TypeScript、WXML 和 WXSS。推荐 Node.js 24 与 npm，版本入口为 [.nvmrc](../.nvmrc) 和 [package.json](../package.json)。在仓库根目录运行 `npm run setup`。
- 完整联调使用 Linux x86_64，推荐 Ubuntu 24.04。Windows 从 PowerShell 调用默认 WSL 2 发行版中的 Bash。可用 `wsl --list --verbose` 确认默认发行版、版本和运行状态。
- 准备工具前，Linux 端应已安装 `build-essential`、`libicu-dev`、`tar`、`gzip` 和根证书。Go 的 WebP 实现使用 CGO，搜索测试需要 ICU。PostgreSQL 须由普通用户启动。
- `npm run setup:local` 下载 Go 1.26.11、PostgreSQL 17.11 的 Linux x86_64 工具包，核对 SHA-256 后装入用户级缓存。下载的归档位于忽略目录 `.local-data/packages/`，不修改系统服务。首次安装需要访问 npm、Go 模块代理和工具包下载站点。Windows 还会在宿主机准备 Go 模块缓存，最终由 Go 按 [go.sum](../backend-go/go.sum) 进行校验。
- 使用已有 Linux 工具链时，可跳过自动安装。需要 PATH 中可用的 Go 1.26.11 或同系列兼容补丁版本，以及 PostgreSQL 17 的 `initdb`、`postgres` 和 `pg_ctl`。可用 `PG_BIN` 指定其 bin 目录。用户级工具缓存存在时优先使用缓存。

## 先跑一次

在根目录执行 `npm run dev:local`，保持终端打开。以下请求可以直接在浏览器中查看，启动前不要向其他地址发送请求。

| 想确认什么 | 本机示例 |
| --- | --- |
| 数据库可用 | [健康状态](http://127.0.0.1:8080/health/db) |
| 食堂、楼层和窗口范围 | [食堂列表](http://127.0.0.1:8080/api/v1/canteens) |
| 首页推荐与窗口 | [首页数据](http://127.0.0.1:8080/api/v1/home/feed) |
| 青禾食堂中的番茄鸡蛋面 | [范围搜索](http://127.0.0.1:8080/api/v1/search?q=%E7%95%AA%E8%8C%84%E9%B8%A1%E8%9B%8B%E9%9D%A2&canteenId=demo-garden) |
| 芝麻热干面的位置与评价 | [菜品详情](http://127.0.0.1:8080/api/v1/dishes/sesame-noodles) · [公开评价](http://127.0.0.1:8080/api/v1/dishes/sesame-noodles/comments) |

导入仓库根目录后，在开发者工具模拟器里依次试试首屏、切换食堂、搜索、菜品详情、评分和饭迹。联调环境只监听回环地址，手机上的回环地址指向手机自身。当前配置用于桌面模拟器。

## 从页面追到数据

1. 从 [app.json](../miniprogram/app.json) 确认入口。主导航由 [main-tabs](../miniprogram/pages/main-tabs/) 组织，核心页面可从 [首页](../miniprogram/pages/home/)、[搜索](../miniprogram/pages/search/) 和 [菜品详情](../miniprogram/pages/dish-detail/) 开始。
2. 先在 [models.ts](../miniprogram/data/models.ts) 看数据形状。页面复用 [food-data-service.ts](../miniprogram/services/food-data-service.ts)，由 [api-client.ts](../miniprogram/services/api-client.ts) 统一处理请求和会话。收藏使用本机快照。游客工程只接受本机 API 和本地资源。
3. [app.go](../backend-go/internal/api/app.go) 注册路由。[catalog.go](../backend-go/internal/api/catalog.go) 处理目录，[home_feed.go](../backend-go/internal/api/home_feed.go) 处理首页，[meal_record_writes.go](../backend-go/internal/api/meal_record_writes.go) 处理私人饭迹。公共接口和受限接口的清单见[注册测试](../backend-go/internal/api/prod_0026_inventory_test.go)。
4. 目录从食堂关联到楼层、窗口、菜品。客户端用接口返回的业务 ID，名称可以重复。筛选应在限量和分页前执行，食堂之间的楼层筛选相互独立。

## 本地数据与身份

[本地启动器](../backend-go/cmd/local/) 每次在新临时目录中初始化 PostgreSQL，使用随机端口与随机凭据，核实数据库目录后执行迁移。业务请求使用无建库、建角色权限的运行账号。它不会拿现成的 `DATABASE_URL` 做初始化，也不读取个人环境文件。

- 本机服务复用 [Go API](../backend-go/internal/api/) 的处理函数。演示启动器在微信身份交换处注入固定虚构身份，禁止向外部服务发起 HTTP 请求。无需真实微信登录、Directus、审核服务、服务器或任何共享密钥。
- 本机共享同一演示身份。游客读取、登录后写入和退出可用于交互验证。多人权限隔离由临时数据库中的 Go 用例验证。请勿上传真实头像、微信凭据、私人照片或笔记。
- 私人饭迹和公开评价有独立的数据路径。照片通过受认证的私有接口读取。收藏和最近浏览等本机快照不等于数据库记录。
- 如果本机出现待审核内容，它不会连接外部审核系统自动发布。[正式 API 入口](../backend-go/cmd/api/) 没有演示身份，也不负责初始化数据库。此仓没有生产部署流程。

## 微信工程与环境隔离

贡献者只需运行 `npm run dev:local` 并导入仓库根目录。无需个人配置、微信凭据或正式工程。修改缓存、页面参数或关闭域名校验都不能选择服务。

| 入口 | 允许的连接 | 登录和数据 |
| --- | --- | --- |
| 仓库根目录，游客模拟器 | 本机 `127.0.0.1:8080` | 虚构身份、临时 PostgreSQL，不调用微信登录 |
| 独立工程，开发版或体验版 | 仅限配置的测试 HTTPS 服务 | 真实微信登录，测试库。两个通道各自保存会话和缓存 |
| 独立工程，正式版 | 仅限配置的正式 HTTPS 服务 | 匹配 AppID 且微信报告为正式版的受支持客户端。保留原有收藏、浏览记录，首次需要身份时重新登录 |
| 独立工程缺少测试域名时的开发版和体验版、错误 AppID、未知版本 | 停止联网 | 不登录、不重试到其他环境 |

运行环境由微信的 [wx.getAccountInfoSync](https://developers.weixin.qq.com/miniprogram/dev/api/open-api/account-info/wx.getAccountInfoSync.html) 提供。模拟器不能连接正式接口。正式版关于页使用微信返回的版本号。预览和审核阶段都要验证测试服务。通道判断用于避免误连，服务端仍须独立鉴权。

### 维护者离线核验

1. 使用已审查的干净提交，先运行 `npm run check:full`。请勿向贡献者的构建任务、PR 工作流或公开日志提供私有配置。
2. 在仓库外建立专用目录，保存 `release.private.json`。替换下方占位符。域名限小写 HTTPS 源站，不含端口、路径、尾斜杠或查询参数。不要放入 AppSecret、数据库地址或用户信息。

   ```json
   {
     "appId": "<微信分配的 AppID>",
     "releaseOrigin": "https://api.example.org",
     "testOrigin": "https://test.example.org"
   }
   ```

3. 生成工具读取 Git 已提交的小程序文件，替换[本机适配器](../miniprogram/config/target.ts)，按[微信通道](../scripts/wechat/target.ts)生成独立工程。它会检查类型、开启合法域名校验、关闭源码映射上传。每次在配置旁新建目录，包含 `project/` 和 `receipt.json`。

   ```sh
   npm run build:wechat -- "<私有配置文件的绝对路径>"
   npm run verify:wechat -- "<同一配置文件的绝对路径>" "<上一步输出的 project 绝对路径>"
   ```

4. 首次导入开发者工具**之前**核验。核验会按当前提交和配置重算文件内容，个人设置文件等额外内容也会触发失败。若工程已被工具改写，应重新生成。保留回执中的提交号与文件摘要，将后续实际上传版本、平台回执和发布时间记录在私有发布记录中。生成和核验命令均不上传、不提审、不部署。

只有离线核验时可以省略 `testOrigin`，此时开发版和体验版不能联网，**请勿提审**。提审前先确认两个域名背后的数据库、媒体、服务凭据和访问权限确实分离，核对微信合法域名，并在测试环境验证登录、评价、私人饭迹与图片。两个不同的域名可能仍指向同一套服务。

### Go 服务入口

低内存测试机可以用 `TEST_MEDIA_MAX_PIXELS` 在解码前限制上传图片的总像素数（宽 × 高）。取值范围为 1 到 25000000，省略时保留原限制。该设置仅用于 `NODE_ENV=test`，不改变 5 MiB 的文件大小上限。

本机演示始终用 [cmd/local](../backend-go/cmd/local/)。[cmd/api](../backend-go/cmd/api/) 启动、健康检查和维护命令都要求显式指定运行环境。替换已有服务前须先核对其实际配置。

| 选择 | 设置来源 | 默认监听 |
| --- | --- | --- |
| `NODE_ENV=test` | 仅读取带 `TEST_` 前缀的业务设置，如 `TEST_DATABASE_URL`、`TEST_SESSION_SECRET`、`TEST_API_PORT`，微信登录也须配置相应的测试服务端凭据 | `127.0.0.1:3001` |
| `NODE_ENV=production` | 正式服务原有的无前缀设置 | `127.0.0.1:3000` |

未选环境会在打开数据库前退出。测试模式会清除 PostgreSQL 客户端的环境覆盖项，并检查同一进程中明显重复的数据库地址、会话密钥及存储目录。实际部署应为两个服务分别提供最小权限账号和独立存储，禁止测试服务访问正式资源。不要把两套凭据装进同一进程。

没有独立微信凭据时，测试服务可显式设置 `TEST_ACCEPT_EXISTING_SESSIONS=true` 来验证测试库中预先创建的短期会话。该选项默认为关闭，仅 `NODE_ENV=test` 有效。它不会创建会话、提供测试登录入口或接受演示码。请求仍须携带有效令牌，受账号状态、到期和撤销检查约束。测试只用虚构身份，禁止从线上复制会话。

如需在受控环境验证微信登录，可改用 `TEST_WECHAT_EXCHANGE_SOCKET` 指向受权限保护的本机 Unix 套接字。仅对 `NODE_ENV=test` 生效。此时不要配置 `TEST_WECHAT_APP_ID` 或 `TEST_WECHAT_APP_SECRET`。测试 API 不需要外网访问，换码失败时不会改用其他登录途径。

该接口只接收 `POST /exchange`，请求体为一次性登录码（`text/plain`）。成功时仅返回 64 个小写十六进制字符组成的测试专用标识。无效码返回 401，限流返回 429，其余异常按不可用处理。换码方须校验调用方、限制请求频率、固定微信上游并使用独立密钥对身份做不可逆映射。不要返回或记录真实微信标识、会话密钥、登录码及凭据。测试 API 在本环境内创建账号和会话，套接字和服务端配置不随源码分发。

## 数据库改动

[迁移清单](../db/migrations.sha256) 是空库初始化的顺序依据。前 28 份文件保留原始字节。两份 `0010` 依次执行微信内容安全迁移、评论审核队列迁移。直接按文件名排序会改变顺序。测试先验证到 `0019` 的兼容布局，再应用后续迁移验证 `0026` 布局。

- 旧 SQL 包含历史数据更新，**仅对启动器创建的新空库执行**。不要对现有库重放。
- 新迁移应先与维护者核对编号，再在 [db/migrations](../db/migrations/) 追加文件及其 SHA-256。清单每行由小写摘要、两个空格和文件名构成。历史文件和既有校验值不变。
- 使用 `npm run check:full` 验证空库初始化、旧布局升级、权限和接口行为。修改演示数据只需改 [demo.sql](../db/demo.sql) 并同步相关断言。

## 遇到问题

| 现象 | 排查方法 |
| --- | --- |
| WSL 找不到 Go 或 PostgreSQL | 确认默认发行版是个人使用的 Linux，再在 Windows 项目根目录执行 `npm run setup:local`。安装时与运行时使用同一 Linux 用户 |
| 下载超时 | 检查宿主机与 WSL 的网络和证书。若默认 Go 模块代理不可达，可在当前终端设置可信的 HTTPS `GOPROXY` 后重试。Windows 下使用单个无账号信息的地址。已校验的本地包可复用，不要禁用校验 |
| 端口已占用或宿主机无法连接 | 确认 8080 没有被其他服务占用，检查 WSL 的本机端口转发，等终端明确提示演示已就绪。不要改成公网地址 |
| 服务重启后仍显示旧内容 | 在开发者工具中清除小程序缓存并刷新。首页支持离线快照，收藏和历史也存放在客户端 |
| 离线编译找不到工具 | Windows 会尝试查找默认安装目录。其他目录可设置 `WECHAT_COMPILER_DIR`，指向同时包含 `wcc` 和 `wcsc` 的目录。没有这些工具时仍可执行 `npm run check` |
| Go 命令显示集成用例被跳过 | 使用 `npm run check:full`，它会为测试创建独立数据库。两项高内存图片测试需要额外的 Linux 资源限制与合成图片，常规检查会单独报告跳过 |

[联调用例](../tests/integration/local-api.test.ts) 仅替换微信网络和本地存储适配层，请求经真实小程序服务到本机 Go 处理函数和 PostgreSQL。它无法验证微信账号权限、审核结果、真机渲染或正式发布。
