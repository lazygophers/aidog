// 市场公钥来源徽标：tooltip 解释清单公钥 / 自填公钥 / 无公钥等的差别。
import { useTranslation } from "react-i18next";
import { Badge } from "../../components/ui/badge";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "../../components/ui/tooltip";

export function KeySourceBadge({ source, testId }: { source: string; testId?: string }) {
  const { t } = useTranslation();
  return (
    <TooltipProvider delayDuration={200}>
      <Tooltip>
        <TooltipTrigger asChild>
          <Badge variant="outline" tabIndex={0} data-testid={testId}>{t(`plugins.market.keySource.${source}`)}</Badge>
        </TooltipTrigger>
        <TooltipContent className="max-w-72">{t(`plugins.market.keySourceTip.${source}`)}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  );
}
