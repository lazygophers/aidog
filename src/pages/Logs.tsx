import { useEffect } from "react";
import { useLogsFilters } from "./Logs/useLogsFilters";
import { useLogsList } from "./Logs/useLogsList";
import { useLogsDetail } from "./Logs/useLogsDetail";
import { DetailPanel } from "./Logs/DetailPanel";
import { ListView } from "./Logs/ListView";

export function Logs({ initialFilter }: { initialFilter?: { platformId?: number; platformName?: string; groupId?: string; groupKey?: string; logId?: string; sessionKey?: string; clients?: string[] } }) {
  const filters = useLogsFilters(initialFilter);
  const list = useLogsList(filters.activeFilter, filters.hasFilter);
  const detail = useLogsDetail();
  const logId = initialFilter?.logId;
  // eslint-disable-next-line react-hooks/exhaustive-deps -- 仅在 logId 变化时打开一次
  useEffect(() => { if (logId) detail.openDetail(logId); }, [logId]);
  // 详情是居中弹窗：叠在列表上，筛选 / 分页状态不受影响，关闭即回到原位。
  const notice = list.error || detail.error;
  const closeNotice = () => { list.clearError(); detail.clearError(); };
  return (
    <>
      <ListView filters={filters} list={list} openDetail={detail.openDetail} copyRow={detail.copyRow} notice={notice} onCloseNotice={closeNotice} />
      <DetailPanel d={{ ...detail, platformMap: filters.platformMap, groupName: filters.groupName }} />
    </>
  );
}
