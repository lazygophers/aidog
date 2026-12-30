# RESOURCES

aidog 路由机制教学资源。全部为一手来源（第 4 类：本项目源码，问题即「本项目怎么做的」故升最高优先）。

## 源码真值源

| 主题 | 位置 | 说明 |
|---|---|---|
| 路由主流程（阶段 0~6） | `internal/router/select.go` | 候选筛选主流程 |
| 单平台短路 / 闸门判定 | `internal/router/select.go` | 单平台短路与闸门判定 |
| 五种排序策略 | `internal/router/order.go` | coding plan 上浮、快过期先用、粘性绑定 |
| 模型槽位匹配 | `internal/router/mapping.go` | opus/sonnet/haiku/gpt 包含匹配 |
| RoutingMode 枚举定义 | `internal/router/types.go` | 5 个取值 |
| 熔断三态 + 失败分类 | `internal/router/health.go`、`internal/router/verdict.go` | 熔断与失败分类 |
| 现有中文文档（极简） | `docs/docs/zh/core-concepts/groups-routing.mdx` | 仅 10 行概述，不足以当讲义 |

## 测试文件（机制行为的事实补充）

`router/test_candidates.rs`（1484 行）、`test_ordering.rs`、`test_mod.rs`——每种边界行为（单平台 bypass、熔断全空回退、peak 审计落库）都有对应测试名可引用。
