# 维护者发行说明

MuxShift 只有一个发行产品，即 Windows amd64 桌面版。每次发布提供便携 ZIP 与按用户安装器两份资产，版本、更新记录与资产必须一一对应，任一环节对不上就不发布。

| 项目 | 内容 |
| --- | --- |
| 版本来源 | 仓库根目录 `VERSION`（`x.y.z`），`CHANGELOG.md` 的同名版本章节 |
| 标签 | annotated tag `vX.Y.Z` |
| 发布渠道 | GitHub Releases |
| 正式资产 | `muxshift-<version>-windows-amd64.zip`（便携 ZIP）与 `muxshift-<version>-windows-amd64-setup.exe`（按用户安装器） |
| 资产内容 | 两种形式得到同一套目录：`muxshift.exe`、`LICENSE`、`VERSION.txt` 在顶层，浏览器扩展在 `extension\`，文档在 `docs\`。发行包不含样例媒体、ffmpeg 或人声分离权重 |

## 发行流程

1. **版本准备随功能或修复的 PR 完成** 同一提交更新版本、双语更新记录与 README 下载信息，版本变化时重新生成 Windows 资源。改动经审查合入 `main` 后才具备发布资格。
2. **打标签是独立步骤** 手动输入精确版本并运行标签工作流。工作流要求版本一致、标签不存在、提交等于当前 `main` 头部且该提交的 CI push 运行全部成功，否则失败。
3. **发布是另一个独立步骤** 输入同一版本后，发布工作流检出标签并核对 `VERSION`。标签提交必须在 `main` 历史中，且该提交的推送 CI 已通过。

   构建及校验脚本生成 ZIP 与第三方许可，并核对双目录构建、提交、路径、PE 资源和扩展文档。

   工作流核验 Inno Setup 安装程序的 SHA-256 和发布者签名，再生成按用户安装器。创建发布草稿前，工作流再次核对远端标签仍指向构建所用的提交。
4. **生成 Release 正文** 发行说明脚本从双语更新记录和实际资产生成正文。标题只写产品名与版本，中文在前、English 在后，各语言列出文件名、大小、SHA-256 与下载链接。
5. **创建草稿并核对后公开** 草稿只上传本版本实际产出的 ZIP、安装器与版本说明，校验和必须与文件一致。公开后不移动标签或替换二进制，正文有误时只修改正文。

版本入口为 `VERSION`、`CHANGELOG.md`、`README.md`、`README.en.md` 和 `desktop\rsrc_windows_amd64.syso`。标签与发布入口为 `.github\workflows\tag.yml`、`.github\workflows\release.yml`、`scripts\release.ps1`、`scripts\verify-release.ps1`、`scripts\build-installer.ps1` 与 `scripts\release-notes.ps1`。
`installer\muxshift.iss` 用 `#error` 拒绝缺少 `extension\manifest.json` 的发布目录。安装器用 `ignoreversion` 覆盖程序文件，并在升级前删除旧的 `extension\`、`docs\` 与旧顶层快捷方式。

## 更新记录规则

- `CHANGELOG.md` 只记录已经实现、与使用或兼容性有关的变化，不记录开发过程、未完成的计划或路线图。
- `[Unreleased]` 随功能累积，发行时整体移入 `[X.Y.Z] - YYYY-MM-DD`。中英文条目语义必须一致。
- 分类按需使用 **新增 / 改进 / 修复 / 安全 / 兼容性 / 移除**，不预留空分类。脚本会拒绝空分类、模板注释和 `TODO`/`TBD` 占位。
- 发布说明只描述可观察行为，位置稳定不等于目标帧已呈现，实验性能力不得写成产品能力。

## 本地构建与校验

```powershell
scripts\winres.ps1
scripts\release.ps1
scripts\verify-release.ps1
scripts\build-installer.ps1
scripts\release-notes.ps1 -Tag vX.Y.Z -Asset <zip> -Setup <setup.exe>
```

`winres.ps1` 只在版本变化时运行，产物需要提交。`release.ps1` 输出 `dist\muxshift-<version>-windows-amd64\` 与同名 ZIP。工作树有未提交改动时它拒绝构建。传入 `-AllowDirty` 后可以构建，但产物版本标为 `+dirty`，不能用于发布。版本块与 `VERSION` 不一致时同样拒绝构建。`verify-release.ps1` 需要 Git、Windows 和可用的 Go 工具链。`build-installer.ps1` 需要 Inno Setup 6。

## 失败与回退

- **构建或校验失败**：不发布。修正后发布新版本、打新标签，不重试覆盖原标签。
- **资产缺漏或内容不符**：删除草稿 Release 与标签，修复后重新执行上述流程。已公开的 Release 不删除或替换二进制。
- **说明有误**：只修改 Release 正文并注明更正，标签与资产保持不变。
- **用户侧回退**：安装上一个已发布版本即可。配置文件保存在用户目录，回退不会删除它，但旧版本不保证能读取新版本写出的配置，回退前先备份。

## 安全要求

- 仓库与发布说明里不出现个人绝对路径、局域网地址、令牌或凭据。
- 构建产物 `dist/` 不入库。`VERSION.txt` 只写版本、提交、构建时间、SHA-256 与 `-version` 输出。
- `THIRD-PARTY.md` 从发布二进制的依赖图生成，只列实际链接的第三方 Go 模块及其许可文本，不列仓库自身模块或未随桌面包发布的 hls.js。生成失败时停止发布。
- 发布日志只保留判断发布状态所需的非敏感证据。
