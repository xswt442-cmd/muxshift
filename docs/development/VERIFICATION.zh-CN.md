# 验证索引

本页列出仓库中的检查、每项检查覆盖什么，以及哪些结论不能由这些检查得出。这里记录的是当前入口与覆盖边界，不是某一次运行的结果。

MuxShift 有两个 Go 模块。桌面端是独立模块，因此在仓库根目录执行的命令不会自动检查桌面客户端。

## 1. Go 模块检查

在仓库根目录运行：

```sh
go vet ./...
go build ./...
go test ./...
go test -race ./...
```

在 `desktop/` 内运行：

```sh
go vet ./...
go build .
go test ./...
go test -race ./...
go vet -tags e2e ./...
go build -tags e2e .
go vet -tags scenarios ./...
go build -tags scenarios .
go test -tags scenarios ./...
```

| 范围 | 覆盖内容 |
| --- | --- |
| 根模块 | 会话与事件时间轴契约、HLS 元信息读取与地址守卫、有界回看缓冲、录像切割与租约、回放 Seek 计划、对齐基础算法、文件锁、网络拨号策略、Web 会话服务、Native Messaging Host，以及设计 Token 生成器 |
| 桌面端默认构建 | 会话恢复、舞台成员、设置、播放器生命周期、回放切换与确认、传输控制、布局、本地化、Windows 辅助函数，以及发行构建不含场景代码 |
| 桌面端 `e2e` 构建 | 编译端到端交互检查使用的自动化挂接 |
| 桌面端 `scenarios` 构建 | 编译并运行由场景标签选中的单元测试。同一标签会启用脚本场景和 WebView 概念验证。 |
| Race detector | 已覆盖包测试中的 Go 并发执行。CI 在 Ubuntu 上运行该命令，不会把下列真窗口场景转换为 Race 测试。 |

默认桌面构建不注册 `-scenario`、`-scenario-decoder` 及其他场景参数。这些参数只存在于使用 `-tags scenarios` 构建的程序中。

## 2. 客户端与工具检查

在仓库根目录运行 JavaScript 和 Python 检查：

```sh
node --check web/app.js
node --check extension/background.js
node --check extension/popup.js
node --test web/app_test.mjs
node --test extension/tests/security.test.mjs
python -m unittest discover -s tools/align -p "test_*.py" -v
python -m unittest discover -s tools/separate -p "test_*.py" -v
```

Node 套件使用内置的 `node:test` 与 `node:assert`，不需要 `package.json` 或 `node_modules`。它们覆盖 Web 端状态轮询与重试上限、扩展地址分类，以及根据配对健康响应识别桌面端重启。

Python 套件自行生成 WAV 与指纹输入，依赖 NumPy；`tools/separate` 套件还需要 `onnxruntime`。它们不需要分离模型或 ONNX 权重。检查内容包括对齐脚本的偏移与非法输入行为、帧哈希的 lag 处理、分离分块形状契约，以及比较工具的 WAV 校验。

共享设计 Token 从 `design/tokens.json` 生成。检查 Web 与桌面端生成文件是否仍与源文件一致：

```sh
go run ./tools/designtokens --check
```

## 3. 构建与发布检查

默认桌面构建就是发行构建：

```powershell
Push-Location desktop
go build .
Pop-Location
```

完整发布流程生成便携目录与 ZIP，检查二进制和包布局，再生成按用户安装器：

```powershell
scripts\release.ps1
scripts\verify-release.ps1
scripts\build-installer.ps1
```

`verify-release.ps1` 把所选版本克隆到两个不同目录并分别构建，检查二进制字节一致、提交自述正确、没有构建路径泄漏、PE 图标与版本资源正确，以及发布包包含扩展与文档。它需要 Git、Windows 和可用的 Go 工具链。`build-installer.ps1` 需要 Inno Setup 6。操作顺序和失败规则见 [RELEASE.md](RELEASE.md)。

## 4. 真窗口场景

构建场景程序并运行一项脚本检查：

```powershell
Push-Location desktop
go build -tags scenarios -o <scenario-binary>.exe .
.\<scenario-binary>.exe -scenario <name> -dir <output> -media <file-or-url>
Pop-Location
```

场景需要可见窗口。最小化或隐藏的窗口不会推进播放器，因此其中的截图与就绪读数无效。部分检查还需要本地媒体服务、样例流或 ffmpeg 与 ffprobe。场景构建可通过 `-help` 列出当前名称。

| 分组 | 场景检查内容 |
| --- | --- |
| 播放生命周期 | 打开与重开来源、交接失败、快速重载、来源替换、重试与关闭 |
| 场景、音频与对齐 | 画面与声音路由、监听控制、手动对齐、探测报告与只读时间轴 |
| 回放与缓冲 | 分片保留、缺口、租约、录像切割、回放事务、Seek 确认与回滚，以及重叠事务 |
| 界面与恢复 | 导航、布局阈值、缩放行为、设置与会话恢复、诊断、取消与页面可见性 |

场景日志与截图属于本地证据，不进入发行包，也不能替代上面的包测试。

## 5. 人工检查

| 检查 | 自动化覆盖不足的原因 |
| --- | --- |
| 在真实浏览器中加载扩展 | 自动化测试可以检查地址规则和受控响应。真实工具栏点击需要用户授予活动标签页权限，在线站点还要按其当前行为检查。 |
| 显示缩放与多显示器 | 场景可以用缩放模拟布局结果，不能复现每台机器的 DPI 切换和显示器组合。 |
| 声音输出 | 电平读数只能说明存在信号，不能说明特定输出设备上的听感。 |
| 长时间运行 | 脚本场景运行数分钟。数小时后的漂移与资源增长仍未测量。 |
| 真实视频对齐 | 自动对齐套件使用合成输入。真实比赛录像的准确度仍需要纳入固定测试素材。 |
| 分离质量 | 仓库不发布 ONNX 权重，因此测试覆盖形状与非法输入，不覆盖模型输出质量。 |
| 回放切换的声音连续性 | 位置或静音状态断言不能证明切换前后的声音连续可听。 |

## 6. 覆盖边界

- CI 不运行真窗口场景，因为其运行环境不提供这些检查使用的可见窗口、媒体输入与交互桌面。
- Windows 是唯一有脚本化真窗口证据的平台。除客户端专项检查另有说明外，其他平台只由包测试覆盖。
- 包测试与语法检查不能证明 HLS 媒体可以解码、目标帧已经显示，或导入的来源一定可以播放。
- 当前没有脚本覆盖“一个来源正在切换时再打开另一个来源”的组合路径。
- 回放 Seek 可以证明计划获得授权、播放器报告的位置已经稳定，不能证明请求的目标帧已经显示。
- 隔离、凭据、重定向与 Origin 检查会降低已知风险，不会审计每个第三方浏览器、编解码器或操作系统行为。
