// types.ts — barrel：统一 re-export 各类型分片。
// 域文件 `import type { X } from "./types"` 保持不变。
// 后端结构体是唯一真值源。
// generated/*（go run ./tools/tsgen -write 产出，禁手改）+ manual.ts（锁定 enum / camelCase DTO /
// 后端其他包 / 无后端同名结构的前端类型，见该文件顶部 6 节分类）。

export * from "./types/generated";
export * from "./types/manual";
