# 吃在武科

武汉科技大学学生团队维护的校园餐饮信息与评价小程序，非学校官方产品。选一个食堂，搜菜名，看同学评价，再按窗口和楼层找到它。饭迹用于记录自己的用餐体验。

开源版使用原生微信小程序、Go 和 PostgreSQL。你可以在本机用虚构菜单体验找菜、评分和记饭迹，无需生产账号、服务器或真实用户数据。

欢迎从[第一批小任务](CONTRIBUTING.md#可以认领的第一批任务)开始，向 `main` 提交 PR。项目采用 [MIT 许可证](LICENSE)，原作者与第三方材料见[署名与第三方声明](NOTICE.md)。

## 第一次运行

准备 Git、Node.js 24 和 npm。只想体验或阅读代码，可以直接克隆下方仓库。打算提交修改，请先[创建自己的 Fork](CONTRIBUTING.md#一次-pr-怎么做)。在 Windows、macOS 或 Linux 上都能运行快速检查。

```sh
git clone https://github.com/scandishoper/eat-in-wust.git
cd eat-in-wust
npm run setup
npm run check
```

要在微信开发者工具中浏览虚构菜单，需要一个本机服务。推荐 Ubuntu 24.04 x86_64，Windows 使用默认的 WSL 2 Ubuntu 发行版。Linux 环境需要普通用户、Bash、tar、GCC、libc 开发头文件和 ICU。Windows 端在仓库根目录打开 PowerShell 即可。

```sh
npm run setup:local
npm run dev:local
```

1. 第一次准备工具时需要联网。看到“本机演示已就绪”后，打开 [本机数据库健康检查](http://127.0.0.1:8080/health/db)，应显示 `database` 为 `reachable`。
2. 在微信开发者工具里导入包含 [project.config.json](project.config.json) 的**仓库根目录**。工程使用游客占位 AppID，模拟器只连接本机 HTTP。不要填入正式账号、微信密钥或服务器地址。
3. 在「青禾食堂」搜索「芝麻热干面」，查看一楼 03 号窗口和评价。再到「云湖食堂」搜索同一道菜，预期为空。两座食堂都有「番茄鸡蛋面」，价格和窗口不同。
4. 在演示账号下试试收藏、半星评分或记一条饭迹。只用虚构文字和示例图片。不要在共享电脑上填写个人信息。

按 `Ctrl+C` 退出本机服务。正常退出会清理临时数据库和服务端媒体。小程序缓存、收藏、最近浏览保存在开发者工具中，需要时可在工具里清除。重启服务会得到新的演示库。

## 提交前验证

| 命令 | 覆盖范围 |
| --- | --- |
| `npm run check` | 小程序类型、页面与组件、样式语法、客户端用例、常见公开风险 |
| `npm run check:wechat` | 可选。调用已安装的微信离线编译器检查 WXML 和 WXSS |
| `npm run check:full` | 包含快速检查、Go 依赖校验、静态检查、竞态检测、空库迁移和客户端到本地 API 的联调 |
| `git diff --check` | 检查补丁空白错误，已暂存的改动加 `--cached` |

完整检查会自行创建临时库并在随机端口启动服务，不需要手动运行 `dev:local`。离线编译不能代替微信模拟器和真机验证。

## 从哪里改

| 想改什么 | 先看这里 |
| --- | --- |
| 首页、搜索、菜品详情 | [小程序页面](miniprogram/pages/) · [组件](miniprogram/components/) |
| 请求、会话、数据字段 | [业务服务](miniprogram/services/food-data-service.ts) · [网络层](miniprogram/services/api-client.ts) · [客户端模型](miniprogram/data/models.ts) |
| 接口、权限、饭迹与评价 | [Go 服务](backend-go/internal/api/) · [路由清单测试](backend-go/internal/api/prod_0026_inventory_test.go) |
| 空库结构、可复现样例 | [有序迁移清单](db/migrations.sha256) · [虚构菜单](db/demo.sql) |
| 参与维护 | [贡献流程与首个任务](CONTRIBUTING.md) · [开发说明](docs/DEVELOPMENT.md) · [安全报告](SECURITY.md) |

日常开发请始终导入游客工程。维护者可以从干净的 Git 提交[离线生成和核验独立微信工程](docs/DEVELOPMENT.md#微信工程与环境隔离)。合并代码、部署后端和发布微信小程序分别由维护者安排。
