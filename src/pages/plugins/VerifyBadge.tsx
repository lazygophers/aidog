// 验真等级标识：语义色小标签 + tooltip 说明；插件行里最醒目的信任信息。
import { useTranslation } from "react-i18next";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";

export function VerifyBadge({ level, testId }: { level: string; testId?: string }) {
  const { t } = useTranslation();
  const tone = level === "sha256_only" ? "wr" : "ok";
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild>
          <span tabIndex={0} data-testid={testId} data-verify={level} className={`ins-tag ${tone}`}>
            {t(`plugins.market.verify.${level}`)}
          </span>
        </TooltipTrigger>
        <TooltipContent className="max-w-72">{t(`plugins.market.verifyTip.${level}`)}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
