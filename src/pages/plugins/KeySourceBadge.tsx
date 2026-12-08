// 市场公钥来源徽标：tooltip 解释清单公钥 / 自填公钥 / 无公钥等的差别。
import { useTranslation } from "react-i18next";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";

export function KeySourceBadge({ source, testId }: { source: string; testId?: string }) {
  const { t } = useTranslation();
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild>
          <span tabIndex={0} data-testid={testId} className="ins-tag">{t(`plugins.market.keySource.${source}`)}</span>
        </TooltipTrigger>
        <TooltipContent className="max-w-72">{t(`plugins.market.keySourceTip.${source}`)}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
