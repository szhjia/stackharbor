//! Complete Chinese rendering of the current installation agreement.
//! Acceptance remains bound to the unchanged canonical English text in install.rs.
pub fn text(
    version: &str,
    publisher: &str,
    team: &str,
    agent_label: &str,
    bundle_id: &str,
    path_block: &str,
) -> String {
    format!(
        r#"StackHarbor 桌面版 — 本地安装协议（{version}）

发布者：{publisher}（Developer ID 团队 {team}）。

StackHarbor 是本地开发工具。本次安装仅适用于当前 macOS 用户，不会安装具有特权的守护进程，不会收集遥测、上传项目文件或向发布者发送命令输出。项目可根据你的工作区 YAML 和明确操作，调用项目自身的网络服务、容器和命令。

接受本协议并选择安装，即表示你授权 StackHarbor 将随应用提供的命令行程序安装到 ~/.local/bin/stackharbor，并将随应用提供的完整智能体技能安装到 ~/.agents/skills/stackharbor。若 ~/.codex 或 ~/.claude 已存在，将在相应的 skills 目录中添加兼容链接。这些集成是必需的。除非你明确选择先备份再迁移，否则已有的非本应用管理项目将予以保留；备份保存在本机的 Application Support 目录中。

应用通过 macOS ServiceManagement 注册不具特权、按需运行的后台引擎（{agent_label}）。客户端需要时才启动引擎，项目服务仅在你明确执行启动操作后运行。关闭窗口、终端或应用不会停止正在运行的项目。登录和重新启动电脑不会重放项目启动操作。请使用明确的工作区停止或关闭操作来停止服务。macOS 可能要求你在“系统设置 > 通用 > 登录项与扩展”中授权。

登录启动是可选项，默认关闭。它仅启动应用，不启动项目服务。你可以在设置中更改此选项。桌面安装另需取得后台引擎授权，该授权是必需的。

可选的 shell PATH 配置会将以下可撤销的管理配置段追加到 ~/.zprofile（zsh）和 ~/.bash_profile（bash）：

{path_block}
卸载时仅移除这一完全相同的配置段，保留其它 shell 内容。你可能需要打开新的终端会话。

StackHarbor 在 ~/Library/Application Support/{bundle_id} 下保存安装清单、协议版本与哈希值及接受时间、已备份的冲突项目，以及经过验证的版本化命令行程序。保留先前客户端的缓存，以便替换应用后仍可管理正在运行的会话。引擎保存本地工作区和恢复记录。应用不会自动重新启动状态不确定的会话。

卸载集成要求引擎处于空闲状态。卸载会注销后台代理和可选登录项，并且只移除清单中记录的、未经修改的集成文件。修改过的项目将保留，供你检查。项目 YAML、项目文件和本地用户历史均予以保留。将应用移到废纸篓不会运行卸载程序。

许可证：StackHarbor 继续依据 MIT 许可证分发。版权所有（c）2026 StackHarbor 贡献者。在此免费授予任何获得本软件及相关文档文件（以下简称“软件”）副本的人不受限制地处置软件的权利，包括但不限于使用、复制、修改、合并、发布、分发、再许可及出售软件副本的权利，以及允许获得软件的人行使上述权利，但须符合以下条件：上述版权声明和本许可声明应包含在软件的所有副本或实质性部分中。本软件按“原样”提供，不附带任何形式的明示或默示保证，包括但不限于适销性、特定用途适用性和不侵权的保证。在任何情况下，无论是因合同、侵权或其它行为而产生的，与软件、软件的使用或其它处置相关的任何索赔、损害赔偿或其它责任，作者或版权持有人均不承担责任。

原始 MIT 许可证及所有随应用提供的第三方声明位于应用的 Resources/licenses 目录中。本协议不减少你的开源许可证权利。
"#
    )
}

#[cfg(test)]
mod tests {
    use super::text;

    #[test]
    fn renders_all_metadata_and_the_exact_shell_block() {
        let path = "# start\nexport PATH=\"$HOME/.local/bin:$PATH\"\n# end\n";
        let rendered = text(
            "version-sentinel",
            "publisher-sentinel",
            "team-sentinel",
            "agent-sentinel",
            "bundle-sentinel",
            path,
        );
        for field in [
            "version-sentinel",
            "publisher-sentinel",
            "team-sentinel",
            "agent-sentinel",
            "bundle-sentinel",
            path,
        ] {
            assert!(rendered.contains(field), "missing field: {field}");
        }
        assert_eq!(rendered.matches(path).count(), 1);
    }

    #[test]
    fn includes_the_complete_installation_and_mit_terms_in_one_language() {
        let rendered = text("version", "publisher", "team", "agent", "bundle", "path");
        for term in [
            "当前 macOS 用户",
            "不会收集遥测",
            "上传项目文件",
            "发送命令输出",
            "~/.local/bin/stackharbor",
            "~/.agents/skills/stackharbor",
            "~/.codex",
            "~/.claude",
            "明确选择先备份再迁移",
            "按需运行的后台引擎",
            "关闭窗口、终端或应用不会停止",
            "登录和重新启动电脑不会重放",
            "登录启动是可选项，默认关闭",
            "后台引擎授权",
            "~/.zprofile",
            "~/.bash_profile",
            "仅移除这一完全相同的配置段",
            "协议版本与哈希值及接受时间",
            "保留先前客户端的缓存",
            "不会自动重新启动状态不确定的会话",
            "要求引擎处于空闲状态",
            "修改过的项目将保留",
            "本地用户历史均予以保留",
            "废纸篓不会运行卸载程序",
            "MIT 许可证",
            "版权所有（c）2026",
            "免费授予",
            "使用、复制、修改、合并、发布、分发、再许可及出售",
            "所有副本或实质性部分",
            "明示或默示保证",
            "适销性、特定用途适用性和不侵权",
            "合同、侵权或其它行为",
            "索赔、损害赔偿或其它责任",
            "作者或版权持有人均不承担责任",
            "Resources/licenses",
            "不减少你的开源许可证权利",
        ] {
            assert!(rendered.contains(term), "missing agreement term: {term}");
        }
        assert!(!rendered.contains("Permission is hereby granted"));
        assert!(!rendered.contains("摘要"));
    }
}
