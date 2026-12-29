# 来源与授权状态

此版本是本地整理中的开源候选。Go 源码作者已同意公开。具体署名、项目代码许可证以及名称与标识的对外使用范围仍待维护者和相应权利人确认。当前没有颁发项目级开源许可证，暂不向外发布或接收公开贡献。

| 材料 | 来源及处理 |
| --- | --- |
| 原生小程序、数据库迁移和测试 | 来自吃在武科项目。保留既有用户路径，整理本机演示配置与虚构数据 |
| Go API | 基于原 Go 实现整理，具体作者署名待确认。新仓的导入提交人不代表代码的全部原作者 |
| [图片缩放实现](backend-go/internal/api/media_scale.go) | 基于 Go Authors 的 `golang.org/x/image/draw` v0.48.0 改写，保留[原版权和许可文本](backend-go/internal/api/media_scale_LICENSE.txt) |
| [演示素材](miniprogram/images/) | 本次为演示版重新绘制的几何图标、空状态插图和分享封面。未包含原 Logo、校徽、群二维码或用户上传内容 |
| [演示菜单](db/demo.sql) | 为本地测试编写的虚构食堂、窗口、菜品、昵称、价格和评价，不作实际就餐参考 |

## 第三方依赖

[Go 模块](backend-go/go.mod)和 [npm 锁文件](package-lock.json)记录版本。下载的模块、编译器和数据库工具未打包进源码，第三方材料保留各自的版权与许可。以下是直接依赖的核对入口。

- MIT 包括 Vitest、PostCSS、pgx、httpsnoop 和可选的 govips。
- Apache-2.0 包括 TypeScript 与 Prometheus 的 client_golang、client_model。
- Go 的 x/image、x/text 和 chai2010/webp 使用 BSD 类许可。分发构建产物前还应核对其包含的原生库、传递依赖和相应声明。
- 本地准备脚本按校验值下载 Go 与 PostgreSQL 工具。微信开发者工具需自行安装，仓库不包含其二进制文件。

发布前应补齐经确认的作者署名和项目级许可文本，并同步更新本页、README 和贡献指南。
