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
2. 先在 [models.ts](../miniprogram/data/models.ts) 看数据形状。页面复用 [food-data-service.ts](../miniprogram/services/food-data-service.ts)，由 [api-client.ts](../miniprogram/services/api-client.ts) 统一处理请求和会话。收藏使用本机快照。客户端只接受本机 API 和本地资源。
3. [app.go](../backend-go/internal/api/app.go) 注册路由。[catalog.go](../backend-go/internal/api/catalog.go) 处理目录，[home_feed.go](../backend-go/internal/api/home_feed.go) 处理首页，[meal_record_writes.go](../backend-go/internal/api/meal_record_writes.go) 处理私人饭迹。公共接口和受限接口的清单见[注册测试](../backend-go/internal/api/prod_0026_inventory_test.go)。
4. 目录从食堂关联到楼层、窗口、菜品。客户端用接口返回的业务 ID，名称可以重复。筛选应在限量和分页前执行，食堂之间的楼层筛选相互独立。

## 本地数据与身份

[本地启动器](../backend-go/cmd/local/) 每次在新临时目录中初始化 PostgreSQL，使用随机端口与随机凭据，核实数据库目录后执行迁移。业务请求使用无建库、建角色权限的运行账号。它不会拿现成的 `DATABASE_URL` 做初始化，也不读取个人环境文件。

- 本机服务复用 [Go API](../backend-go/internal/api/) 的处理函数。演示启动器在微信身份交换处注入固定虚构身份，禁止向外部服务发起 HTTP 请求。无需真实微信登录、Directus、审核服务、服务器或任何共享密钥。
- 本机共享同一演示身份。游客读取、登录后写入和退出可用于交互验证。多人权限隔离由临时数据库中的 Go 用例验证。请勿上传真实头像、微信凭据、私人照片或笔记。
- 私人饭迹和公开评价有独立的数据路径。照片通过受认证的私有接口读取。收藏和最近浏览等本机快照不等于数据库记录。
- 如果本机出现待审核内容，它不会连接外部审核系统自动发布。[正式 API 入口](../backend-go/cmd/api/) 没有演示身份，也不负责初始化数据库。此仓没有生产部署流程。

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
