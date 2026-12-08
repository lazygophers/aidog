// 导入导出子系统的共享 UI primitives（纯展示组件）。
// 抽自原 ImportExport.tsx L700-1140。SectionHeader/TextButton 合并了 CcSwitchImport.tsx 的
// SectionHeaderSimple/TextButtonSimple（签名一致、实现等价），CcSwitchImport 改 import 消重。

import { IconCheck } from "../../icons";
import { Button } from "@/components/ui/button";

/** section 头：标题 + 描述（设置页区块标题样式）。 */
export function SectionHeader({ title, desc }: { icon?: string; title: string; desc: string }) {
  return (
    <div className="st-sh2">
      <div>
        <h3>{title}</h3>
        <p>{desc}</p>
      </div>
    </div>
  );
}

/** 文字按钮（全选/反选/批量），accent 文字、无填充。 */
export function TextButton({ onClick, children }: { onClick: () => void; children: React.ReactNode }) {
  return (
    <Button variant="outline"
      onClick={onClick}
      style={{
        background: "transparent",
        border: "none",
        color: "var(--accent)",
        fontSize: 14,
        fontWeight: 500,
        cursor: "pointer",
        padding: 0,
      }}
    >
      {children}
    </Button>
  );
}

/** scope 选择行：整行可点 toggle，左侧复选框 + 标题 + 说明。 */
export function ScopeCard({
  label,
  desc,
  selected,
  indeterminate,
  onToggle,
}: {
  icon?: string;
  label: string;
  desc: string;
  selected: boolean;
  indeterminate?: boolean;
  onToggle: () => void;
}) {
  return (
    <div
      className="st-sr"
      role="button"
      tabIndex={0}
      aria-pressed={selected}
      onClick={onToggle}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onToggle();
        }
      }}
      style={{ gridTemplateColumns: "auto minmax(0,1fr)", gap: 14, cursor: "pointer" }}
    >
      <CheckBox checked={selected} indeterminate={indeterminate} />
      <div className="l">
        <b>{label}</b>
        <small>{desc}</small>
      </div>
    </div>
  );
}

/** 导出成功消息卡（含文件路径，语义成功色）。 */
export function SuccessPathCard({ message }: { message: string }) {
  return (
    <div
      className="glass-elevated"
      style={{
        padding: 12,
        borderRadius: "var(--radius-md)",
        border: "1px solid var(--color-success)",
        background: "var(--color-success-bg)",
        display: "flex",
        alignItems: "center",
        gap: 10,
      }}
    >
      <IconCheck size={16} color="var(--color-success)" strokeWidth={2.5} style={{ flexShrink: 0 }} />
      <span
        style={{
          fontSize: 14,
          color: "var(--text-primary)",
          overflow: "hidden",
          textOverflow: "ellipsis",
          whiteSpace: "nowrap",
        }}
        title={message}
      >
        {message}
      </span>
    </div>
  );
}

/** 导入入口（虚线区）：点击触发 open；原生拖入时 active=true 高亮。 */
export function DropZone({ onClick, active, title, hint }: { onClick: () => void; active: boolean; title: string; hint: string }) {
  return (
    <div
      role="button"
      tabIndex={0}
      className="st-drop"
      onClick={onClick}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onClick();
        }
      }}
      style={{ cursor: "pointer", borderColor: active ? "var(--accent)" : undefined, background: active ? "var(--accent-subtle)" : undefined }}
    >
      <b>{title}</b>
      {hint}
    </div>
  );
}

/** 小复选框（受控 √ 方块，accent 选中态）。 */
export function CheckBox({ checked, indeterminate }: { checked: boolean; indeterminate?: boolean }) {
  const on = checked || indeterminate;
  return (
    <span
      style={{
        width: 16,
        height: 16,
        flexShrink: 0,
        borderRadius: "var(--radius-sm)",
        display: "inline-flex",
        alignItems: "center",
        justifyContent: "center",
        border: `1px solid ${on ? "var(--accent-edge)" : "var(--border)"}`,
        background: on ? "var(--primary)" : "transparent",
        transition: "var(--transition)",
      }}
    >
      {checked && !indeterminate && <IconCheck size={11} color="var(--primary-foreground)" strokeWidth={3} />}
      {indeterminate && <span style={{ width: 8, height: 2, background: "var(--primary-foreground)", borderRadius: 1 }} />}
    </span>
  );
}

/** 折叠箭头（▸ 旋转，open 时 90°）。 */
export function Chevron({ open }: { open: boolean }) {
  return (
    <svg
      width={12}
      height={12}
      viewBox="0 0 24 24"
      fill="none"
      stroke="var(--text-tertiary)"
      strokeWidth={2.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      style={{ transform: open ? "rotate(90deg)" : "none", transition: "var(--transition)", flexShrink: 0 }}
    >
      <polyline points="9 18 15 12 9 6" />
    </svg>
  );
}

/** meta 行：左 label（次级）右 value（主）。 */
export function MetaRow({ label, value }: { label: string; value: string }) {
  return (
    <div style={{ display: "flex", alignItems: "baseline", gap: 8, fontSize: 14 }}>
      <span style={{ color: "var(--text-tertiary)", minWidth: 72 }}>{label}</span>
      <span style={{ color: "var(--text-primary)", fontWeight: 500, wordBreak: "break-all" }}>{value}</span>
    </div>
  );
}

/** 3 段分段控件（覆盖/跳过/重命名）。 */
export function Segmented({
  value,
  options,
  onSelect,
}: {
  value: string;
  options: { id: string; label: string }[];
  onSelect: (id: string) => void;
}) {
  return (
    <div
      style={{
        display: "inline-flex",
        borderRadius: "var(--radius-sm)",
        border: "1px solid var(--border)",
        overflow: "hidden",
      }}
    >
      {options.map((opt, i) => {
        const active = value === opt.id;
        return (
          <Button variant="outline"
            key={opt.id}
            onClick={() => onSelect(opt.id)}
            style={{
              padding: "5px 12px",
              fontSize: 14,
              fontWeight: active ? 600 : 500,
              cursor: "pointer",
              border: "none",
              borderLeft: i > 0 ? "1px solid var(--border)" : "none",
              background: active ? "var(--accent-subtle)" : "transparent",
              color: active ? "var(--accent)" : "var(--text-secondary)",
              transition: "var(--transition)",
            }}
          >
            {opt.label}
          </Button>
        );
      })}
    </div>
  );
}
