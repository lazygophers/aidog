// 「请求怎么走」示意图：MCP 调用与网关代执行 → 搜索调度 → 已启用来源（顺序 / 并发），底部 tool_log。
// 流动小点沿连线循环（SMIL animateMotion）；来源数随已启用列表变化，高度随之伸缩。
import { useId } from "react";

export interface FlowSource { id: string; name: string; sub: string }
const HUES = ["#5566EE", "#16A99A", "#EE8460", "#DDA21C", "#DB5A8B", "#3D97E0", "#8D6AE6"];
const SP = 54;

export function FlowSvg({ sources, parallel, labels }: {
  sources: FlowSource[];
  parallel: boolean;
  labels: { mcp: string; mcpSub: string; gateway: string; gatewaySub: string; core: string; log: string; logSub: string; note: string };
}) {
  const uid = useId().replace(/:/g, "");
  const n = sources.length;
  const H = Math.max(290, n * SP + 120);
  const cy = (n * SP) / 2 + 20;
  const coreX = 150, coreW = 98, coreH = 40;
  const srcX = 276, srcW = 124, srcH = 42;
  const left = [
    { y: cy - 62, name: labels.mcp, sub: labels.mcpSub },
    { y: cy + 18, name: labels.gateway, sub: labels.gatewaySub },
  ];
  const paths: { d: string; color: string; dur: number; begin: number }[] = [];
  left.forEach((l, i) => {
    const y1 = l.y + 21;
    paths.push({ d: `M104 ${y1} C ${128} ${y1}, ${128} ${cy}, ${coreX} ${cy}`, color: HUES[i === 0 ? 0 : 2], dur: 2.4, begin: i * 0.9 });
  });
  sources.forEach((_, i) => {
    const y = 20 + i * SP + srcH / 2;
    paths.push({ d: `M${coreX + coreW} ${cy} C ${coreX + coreW + 36} ${cy}, ${srcX - 36} ${y}, ${srcX} ${y}`, color: HUES[i % HUES.length], dur: parallel ? 2.2 : 2.2 + i * 0.35, begin: parallel ? 0 : i * 0.8 });
  });
  const logY = H - 78;
  return (
    <svg viewBox={`0 0 400 ${H}`} role="img" aria-label={labels.core}>
      {paths.map((p, i) => <path key={i} id={`${uid}p${i}`} className="ln" d={p.d} stroke={p.color} strokeOpacity=".55" />)}
      <path id={`${uid}lg`} className="ln" d={`M${coreX + coreW / 2} ${cy + coreH / 2} L ${coreX + coreW / 2} ${logY}`} stroke="var(--input)" strokeDasharray="4 4" />
      {paths.map((p, i) => (
        <circle key={`d${i}`} r="3.4" fill={p.color}>
          <animateMotion dur={`${p.dur}s`} repeatCount="indefinite" begin={`-${p.begin}s`}><mpath href={`#${uid}p${i}`} /></animateMotion>
        </circle>
      ))}
      {left.map((l, i) => (
        <g key={i}>
          <rect className="nd" x="0" y={l.y} width="104" height="42" rx="9" />
          <rect x="0" y={l.y} width="3" height="42" rx="1.5" fill={HUES[i === 0 ? 0 : 2]} />
          <text x="12" y={l.y + 18} fontSize="14" fontWeight="600">{l.name}</text>
          <text className="t2" x="12" y={l.y + 35} fontSize="14">{l.sub}</text>
        </g>
      ))}
      <rect className="nd core" x={coreX} y={cy - coreH / 2} width={coreW} height={coreH} rx="10" />
      <text x={coreX + coreW / 2} y={cy + 5} fontSize="14" fontWeight="600" textAnchor="middle">{labels.core}</text>
      {sources.map((s, i) => {
        const y = 20 + i * SP;
        return (
          <g key={s.id}>
            <rect className="nd" x={srcX} y={y} width={srcW} height={srcH} rx="9" />
            <rect x={srcX} y={y} width="3" height={srcH} rx="1.5" fill={HUES[i % HUES.length]} />
            <text x={srcX + 12} y={y + 18} fontSize="14" fontWeight="600">{s.name}</text>
            <text className="t2" x={srcX + 12} y={y + 35} fontSize="14">{s.sub}</text>
          </g>
        );
      })}
      <rect className="nd" x={coreX - 10} y={logY} width={coreW + 20} height="40" rx="9" />
      <text x={coreX + coreW / 2} y={logY + 17} fontSize="14" fontWeight="600" textAnchor="middle">{labels.log}</text>
      <text className="t2" x={coreX + coreW / 2} y={logY + 34} fontSize="14" textAnchor="middle">{labels.logSub}</text>
      <text className="lbl" x="400" y={H - 10} fontSize="14" textAnchor="end">{labels.note}</text>
    </svg>
  );
}
