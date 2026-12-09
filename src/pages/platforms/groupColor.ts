// 分组色条：按分组 id 轮换固定调色，分组头、各组优先级、编辑页所属分组共用。
const PALETTE = [
  "var(--primary)",
  "var(--color-warning)",
  "var(--color-success)",
  "var(--chart-6)",
  "var(--color-danger)",
  "var(--text-secondary)",
];

export function groupColor(gid: number): string {
  return PALETTE[Math.abs(gid - 1) % PALETTE.length];
}
