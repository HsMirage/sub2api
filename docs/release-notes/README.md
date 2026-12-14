# 发版说明

每个 tag 对应一份 `<tag>.md`，例如 v2.0.9 对应 `v2.0.9.md`。

## 规则

1. 打 tag **之前**先把 `docs/release-notes/<tag>.md` 写好并提交。
2. 文件内容会原样成为 GitHub Release 的正文，**不要**在里面再写安装说明——
   安装段落由 `.goreleaser.yaml` 的 `release.footer` 自动追加。
3. 说明为空会导致 Release workflow 直接失败，避免发出没有说明的版本。

## 优先级

Release workflow 取说明的顺序：

1. `docs/release-notes/<tag>.md`（推荐，可评审、可回看）
2. annotated tag message 的 body（兼容旧 tag）

两者都为空时 workflow 报错退出。

## 格式

按「本版重点、变更清单、迁移与上线、回滚与验证」四段组织。写清迁移编号、配置变动和用户能感受到的变化。
生成脚本从 [TEMPLATE.md](TEMPLATE.md) 读取上线和回滚步骤。更新模板后，分别用有迁移和无迁移的版本区间生成草稿，核对清单和实际操作。详见[发版及升级规范](../agents/release-notes.md#升级及回退)。
