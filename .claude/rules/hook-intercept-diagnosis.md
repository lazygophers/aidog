# 核对钩子和权限规则是否拦截

用户报告命令未被拦截时，在 `~/.claude/projects/<项目>/*.jsonl` 中找对应的 `tool_use`，核对前后的 `permissionDecision` 和 `reasonCode`。若钩子返回 `ask` 且用户批准，记录实际决策。确认规则失效后再修。

`Bash(mysql:*)` 按命令前缀匹配。`docker exec … mysql` 这类嵌套命令需由钩子拦截。改动 `src-tauri/defaults/settings/*.json` 后运行 `yarn check:defaults`。

## 按钩子事件能力选择

- `PreToolUse` 可用 `permissionDecision` 返回 `deny` 或 `ask`。
- `UserPromptSubmit` 可用 `additionalContext` 添加上下文。`SessionStart`、`PostToolUse` 等同步事件也可按各自契约传回结果。
- `InstructionsLoaded`、`CwdChanged`、`Stop` 等异步事件的 JSON 输出会被丢弃，包括 `systemMessage` 和 `additionalContext`。这些事件可用于通知或写文件。依靠提示改变行为时，使用支持传回提示的事件。

[Claude Code 钩子文档的「决策控制」节](https://code.claude.com/docs/zh-CN/hooks)
