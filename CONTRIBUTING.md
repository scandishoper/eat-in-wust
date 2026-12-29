# 参与吃在武科

欢迎校友和其他贡献者一起改善找菜、看评价和记录用餐的体验。第一次贡献可以只写一条测试，或写清一个别人能复现的问题。

本项目使用 [MIT 许可证](LICENSE)。提交 PR 前请确认你有权按相同许可贡献自己的修改。使用第三方材料时，请保留其原许可和署名，并在 [NOTICE.md](NOTICE.md) 中注明来源。

## 一次 PR 怎么做

修错字、改文档、补用例可以直接提 PR。涉及新功能、接口、权限、数据库或大幅重构时，先在 [Issue](https://github.com/scandishoper/eat-in-wust/issues/new/choose) 里说明场景和可验证的结果。安全问题请走[私密报告](SECURITY.md)。

**1. 从最新的主分支开始。** [Fork 仓库](https://github.com/scandishoper/eat-in-wust/fork)，将下方的 `YOUR-USERNAME` 换成你的 GitHub 用户名。以补充搜索测试为例，前 3 行只需在首次克隆时执行。

```sh
git clone https://github.com/YOUR-USERNAME/eat-in-wust.git
cd eat-in-wust
git remote add upstream https://github.com/scandishoper/eat-in-wust.git
git fetch upstream
git switch --no-track -c test/search-scope upstream/main
npm run setup
```

**2. 改动并验证。** 一个 PR 解决一个问题。只改相关文件，使用 [db/demo.sql](db/demo.sql) 的虚构数据。运行 `npm run check` 和 `git diff --check`。改动接口、会话、数据库或跨端行为时，按 [README](README.md) 准备本机工具后运行 `npm run check:full`。没有 Linux 环境时，可在 PR 中注明本地已验证的部分，并查看 CI 结果。

**3. 检查并推送到自己的 Fork。** 将示例中的文件、提交说明和分支换成自己的。提交前先检查暂存差异，确认只包含本次改动。

```sh
git add -- tests/client/filter-pages-client.test.ts
git diff --cached --check
git diff --cached
git commit -m "test: cover clearing the canteen filter after an empty search"
git push -u origin test/search-scope
```

**4. 创建 PR。** 在自己的 Fork 点击 **Compare & pull request**，目标选 `scandishoper/eat-in-wust` 的 `main`。按模板写清复现步骤、改动效果、验证结果和未验证的部分。首次贡献可能需要维护者批准运行检查。收到反馈后继续推送同一分支即可。

合并前需通过 `Client, Go and PostgreSQL` 检查并解决评审讨论。维护者使用 Squash 合并。合并不会部署服务或发布微信小程序。

## 评审时会看什么

- 首页以食堂为范围，优先展示菜品、口碑和位置。楼层用于定位或筛选。保持微信原生 TypeScript、WXML 和 WXSS，保留加载、空内容、失败和正常四种状态。
- 用业务 ID 关联食堂、楼层、窗口和菜品，不假定它们的数量、名称或排列顺序固定。开源版不接入交易、支付或配送。
- 私人饭迹与公开评价分开。改动权限时用虚构的多个身份验证本人、其他人和未登录场景。不要把私人图片放进公共缓存。
- 提交第三方代码、图片、字体或图标时说明来源、授权和署名。不要提交账号、群二维码、个人配置、正式接口、真实评论、菜品照片、数据库备份或未经同意的截图。
- 新增接口时更新 Go 测试和小程序契约。修改样式时附带虚构数据的截图或说明尚未验证的机型。涉及存储和权限时写清兼容性和回退方法。

## 可以认领的第一批任务

| 任务 | 可以从这里开始 | 怎样算完成 |
| --- | --- | --- |
| 搜索空结果后恢复筛选 | [筛选交互测试](tests/client/filter-pages-client.test.ts) | 在云湖搜索热干面，清除食堂限制后保留关键词并重新取得结果 |
| 长菜名与大字号 | [菜品卡片](miniprogram/components/dish-card/) | 使用虚构的长名称，检查小屏下评分和位置仍可读，记录字号与复现步骤 |
| 新电脑安装体验 | [本地开发](docs/DEVELOPMENT.md) | 按 README 从空目录跑通，把遇到的第一处问题和可复现的解决方法写入文档 |

日常菜单、价格、营业时间纠错由内容维护者核实。公开仓库只接受使用虚构数据重现的程序问题。
