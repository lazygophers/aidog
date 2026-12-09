import { invoke } from "../transport";

export type VariableClient = "claude_code" | "codex";

export interface Variable {
  key: string;
  value: string;
  /** 生效的客户端；缺省 / 空 = 两边都生效。 */
  clients?: VariableClient[];
}

/** 变更历史的一项（只含键名，不含值）。 */
export interface VariableChange {
  key: string;
  kind: "added" | "changed" | "removed" | "scope";
  clients: VariableClient[];
}

export interface VariablesHistoryEntry {
  /** 毫秒 Unix。 */
  at_ms: number;
  changes: VariableChange[];
  /** 本次保存实际写到的客户端配置。 */
  written: VariableClient[];
}

export const variablesApi = {
  /** 独立保存：按每个变量的 clients 写入 Claude Code / Codex（缺省两边）；空值 = 撤销。 */
  save: (variables: Variable[]) => invoke<void>("variables_save", { variables }),
  /** 变更历史（新到旧，最多 50 条）。 */
  history: () => invoke<VariablesHistoryEntry[]>("variables_history"),
};
