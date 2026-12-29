# 署名与第三方声明

**Copyright (c) 2026 Eat in WUST contributors**

吃在武科由武汉科技大学学生团队发起。感谢最初开发微信小程序、Go 服务、数据库和测试的同学，以及参与设计、试用、反馈和后续维护的贡献者。早期工作以项目贡献者集体署名，导入提交的账号只记录这次整理工作。后续贡献可在 Git 提交与 PR 中查阅。

除另有标注的第三方材料外，本仓库的原创代码、文档和演示素材按 [MIT 许可证](LICENSE) 发布。复制或分发本项目或其重要部分时，请保留版权和许可声明。第三方材料按各自的许可使用。

本项目由学生独立维护。校名仅用于说明服务对象。仓库不包含校徽、原项目 Logo、线上菜单、用户上传内容或生产凭据，也不代表学校对本项目或衍生版本的认可。

## 项目材料

| 材料 | 来源及处理 |
| --- | --- |
| 原生小程序、数据库迁移和测试 | 来自吃在武科项目。保留既有用户路径，整理本机演示配置与虚构数据 |
| [Go API](backend-go/) | 由原项目的 Go 后端作者开发，开源版保留餐饮信息、评价和私人饭迹等功能，并加入隔离的本机演示入口 |
| [图片缩放实现](backend-go/internal/api/media_scale.go) | 基于 Go Authors 的 `golang.org/x/image/draw` v0.48.0 改写，保留[原版权和许可文本](backend-go/internal/api/media_scale_LICENSE.txt) |
| [演示素材](miniprogram/images/) | 本次为演示版重新绘制的几何图标、空状态插图和分享封面。未包含原 Logo、校徽、群二维码或用户上传内容 |
| [演示菜单](db/demo.sql) | 为本地测试编写的虚构食堂、窗口、菜品、昵称、价格和评价，不作实际就餐参考 |

## 第三方依赖

[Go 模块](backend-go/go.mod)和 [npm 锁文件](package-lock.json)记录版本。下载的模块、编译器和数据库工具未打包进源码，第三方材料保留各自的版权与许可。以下是直接依赖的核对入口。

- MIT 包括 Vitest、PostCSS、pgx、httpsnoop 和可选的 govips。
- Apache-2.0 包括 TypeScript 与 Prometheus 的 client_golang、client_model。
- Go 的 x/image、x/text 和 chai2010/webp 使用 BSD 类许可。分发构建产物前还应核对其包含的原生库、传递依赖和相应声明。
- 本地准备脚本按校验值下载 Go 与 PostgreSQL 工具。微信开发者工具需自行安装，仓库不包含其二进制文件。
