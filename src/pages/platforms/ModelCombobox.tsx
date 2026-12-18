// ModelCombobox — 模型 id 组合框（输入 + 可搜索下拉）。ModelsMatrixSection 单元格与
// DirectModelsSection 共用；候选来源 = 拉取列表 availableModels，缺省回落 registry 默认列表。
import React, { useEffect, useState } from "react";
import type { TFunction } from "i18next";
import type { Protocol } from "../../services/api";
import { pinyinMatch, usePinyinReady } from "../../utils/pinyin";
import { getDefaultModelList } from "../../domains/platforms";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { ModelPriceTag } from "../../components/shared";
import { useModelPrices } from "../../domains/platforms/modelPrices";

/** 候选列表：availableModels 非空用之，否则 registry 默认列表（getDefaultModelList async，effect 缓存）。 */
export function useModelCandidates(availableModels: string[], protocol: Protocol): string[] {
  const [defaultList, setDefaultList] = useState<string[]>([]);
  useEffect(() => {
    let cancelled = false;
    (async () => {
      const list = await getDefaultModelList(protocol);
      if (!cancelled) setDefaultList(list);
    })();
    return () => { cancelled = true; };
  }, [protocol]);
  return availableModels.length > 0 ? availableModels : defaultList;
}

export function ModelCombobox({
  value, onChange, onSelect, source, exclude, selected, protocol, open: openProp, onOpenChange,
  placeholder, inputProps, inputStyle, t,
}: {
  value: string;
  onChange: (v: string) => void;
  onSelect: (v: string) => void;
  source: string[];
  /** 已选模型（同一列表）：从候选中去掉，精确比较。 */
  exclude?: string[];
  /** 多选模式：已选项留在候选里打勾（data-state=checked），点选不关下拉，由 onSelect 自行切换。 */
  selected?: string[];
  protocol: Protocol;
  /** 受控开合（矩阵整表单开）；缺省走内部 state。 */
  open?: boolean;
  onOpenChange?: (o: boolean) => void;
  placeholder?: string;
  inputProps?: React.InputHTMLAttributes<HTMLInputElement> & { "data-testid"?: string };
  inputStyle?: React.CSSProperties;
  t: TFunction;
}) {
  const [innerOpen, setInnerOpen] = useState(false);
  const active = openProp ?? innerOpen;
  const setActive = onOpenChange ?? setInnerOpen;
  const priceMap = useModelPrices(protocol, source);
  const candidates = exclude ? source.filter((m) => !exclude.includes(m)) : source;
  const hasDropdown = candidates.length > 0;
  const query = value.trim().toLowerCase();
  usePinyinReady(!!query); // 加载完成触发重渲染，下面的过滤每次渲染重算
  const filtered = hasDropdown
    ? (query ? candidates.filter((m) => pinyinMatch(query, m)) : candidates)
    : [];
  const open = active && filtered.length > 0;
  // 选中格尾紧凑价：flex 兄弟节点右对齐占位，不叠加在文本上（无 maxWidth 省略）
  const cellPrice = value ? priceMap.get(value) : undefined;
  return (
    <Popover open={open} onOpenChange={(o) => { if (!o) setActive(false); }}>
      <PopoverAnchor asChild>
        {/* 窄位时紧凑价整块换行到输入框下方（可增高），输入框保底 120px 不被价格挤没 */}
        <div style={{ display: "flex", alignItems: "center", flexWrap: "wrap", gap: 4, width: "100%" }}>
          <div style={{ position: "relative", flex: 1, minWidth: 120 }}>
            <Input
              className="input"
              style={{ width: "100%", fontSize: 14, padding: "6px 8px", paddingRight: hasDropdown ? 24 : undefined, ...inputStyle }}
              placeholder={placeholder ?? t("platform.models_placeholder", "e.g. claude-sonnet-4-5")}
              {...inputProps}
              value={value}
              onChange={(e) => {
                onChange(e.target.value);
                if (hasDropdown) setActive(true);
              }}
              onFocus={() => {
                if (hasDropdown) setActive(true);
              }}
            />
            {hasDropdown && (
              <Button
                variant="ghost"
                size="icon"
                data-testid="model-combobox-toggle"
                style={{
                  position: "absolute", right: 2, top: "50%", transform: "translateY(-50%)",
                  width: 22, height: 22, minWidth: 22, padding: 0,
                  color: "var(--text-tertiary)", cursor: "pointer",
                }}
                onMouseDown={(e) => {
                  e.preventDefault();
                  setActive(!active);
                }}
                title={t("platform.selectModel")}
              >
                ▾
              </Button>
            )}
          </div>
          <ModelPriceTag info={cellPrice} compact />
        </div>
      </PopoverAnchor>
      <PopoverContent
        align="start"
        className="glass-elevated"
        style={{ width: "max(var(--radix-popover-trigger-width), 320px)", maxWidth: "var(--radix-popover-content-available-width)", maxHeight: 200, overflowY: "auto", padding: 4 }}
        // 焦点留在 input 内以继续输入过滤（下拉在 portal，不抢焦点）。
        onOpenAutoFocus={(e) => e.preventDefault()}
      >
        {filtered.map((m) => (
          <Button
            key={m}
            variant="ghost"
            data-testid={`model-option-${m}`}
            {...(selected && { "data-state": selected.includes(m) ? "checked" : "unchecked", "aria-selected": selected.includes(m) })}
            style={{
              width: "100%",
              height: "auto",
              whiteSpace: "normal",
              justifyContent: "flex-start",
              flexDirection: "column",
              gap: 8,
              padding: "6px 12px",
              fontSize: 14,
              fontWeight: value === m ? 600 : 400,
              color: value === m ? "var(--accent)" : "var(--text-primary)",
              background: value === m ? "var(--accent-subtle)" : "transparent",
              borderRadius: "var(--radius-sm)",
            }}
            onMouseDown={(e) => {
              e.preventDefault();
              onSelect(m);
              if (!selected) setActive(false);
            }}
          >
            <span style={{ display: "flex", alignItems: "flex-start", gap: 8, width: "100%" }}>
              {selected && (
                <span aria-hidden style={{ width: 12, color: "var(--primary)" }}>{selected.includes(m) ? "✓" : ""}</span>
              )}
              {/* 模型名完整可见：可断行不省略；价格整块另起一行（flex-end 右对齐） */}
              <span style={{ flex: 1, minWidth: 0, overflowWrap: "anywhere", textAlign: "left" }}>{m}</span>
            </span>
            <ModelPriceTag info={priceMap.get(m)} style={{ alignSelf: "flex-end", maxWidth: "100%", whiteSpace: "normal", overflowWrap: "anywhere" }} />
          </Button>
        ))}
      </PopoverContent>
    </Popover>
  );
}
