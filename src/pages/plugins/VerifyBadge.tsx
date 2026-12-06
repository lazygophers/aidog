// 验真等级标识：图标 + 语义色文案 + tooltip 说明；插件行首最醒目的信任信息。
import { BadgeCheck, ShieldAlert, ShieldCheck } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";
import { OK_TEXT, WARN_TEXT } from "./marketUtil";

const ICON = { official: BadgeCheck, signed: ShieldCheck, sha256_only: ShieldAlert } as const;

export function VerifyBadge({ level, testId }: { level: string; testId?: string }) {
  const { t } = useTranslation();
  const Icon = ICON[level as keyof typeof ICON] ?? ShieldAlert;
  const tone = level === "sha256_only" ? WARN_TEXT : OK_TEXT;
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild>
          <span
            tabIndex={0}
            data-testid={testId}
            data-verify={level}
            className={`inline-flex items-center gap-1 text-sm font-medium ${tone}`}
          >
            <Icon className="size-4 shrink-0" aria-hidden="true" />
            {t(`plugins.market.verify.${level}`)}
          </span>
        </TooltipTrigger>
        <TooltipContent className="max-w-72">{t(`plugins.market.verifyTip.${level}`)}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
