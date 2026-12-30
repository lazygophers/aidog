// MCP 主列表就近测试：插件分发的 server 行内标出所属插件。mockDesktop 拦截 transport 的桌面路径。
import { beforeEach, describe, expect, it } from "vitest";
import { mockDesktop, clearDesktop } from "../../test/desktopMock";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { McpView } from "./McpView";
import { useMcpData } from "./useMcpData";
import type { McpServerInfo } from "../../services/api";

const SERVER = (name: string): McpServerInfo => ({
  id: 1, name, transport: "stdio", command: "node", args: [], env: {}, url: "",
  headers: {}, enabledAgents: [], createdAt: 0, updatedAt: 0, description: "",
});

function Page() {
  return <McpView d={useMcpData()} />;
}

describe("McpView plugin origin", () => {
  beforeEach(() => clearDesktop());

  it("marks servers that came with a plugin", async () => {
    mockDesktop((cmd: string) => {
      if (cmd === "mcp_list") return [SERVER("docs"), SERVER("mine")];
      if (cmd === "plugins_bundle_list") {
        return { plugins: [{ name: "demo", source: "/x", scope: null, projectPath: null, canOperate: true, operationError: null, pick: null, agents: [], on: true, skills: [], subagents: [], hooks: [], servers: ["docs"], left: [], external: false }], warnings: [] };
      }
      return null;
    });
    render(<Page />);
    await screen.findByText("mine");
    await waitFor(() => expect(screen.queryByTestId("mcp-plugin-docs")).not.toBeNull());
    expect(screen.queryByTestId("mcp-plugin-mine")).toBeNull();
  });

  it("粘贴导入不在主版面，收在更多菜单", async () => {
    mockDesktop((cmd: string) => (cmd === "mcp_list" ? [SERVER("docs")] : null));
    render(<Page />);
    await screen.findByText("docs");
    expect(screen.queryByTestId("mcp-paste")).toBeNull();
    fireEvent.keyDown(screen.getByTestId("mcp-more"), { key: "Enter" });
    expect(screen.getByTestId("mcp-more-paste")).not.toBeNull();
  });
});

describe("McpView 数据源接线", () => {
  beforeEach(() => clearDesktop());

  it("配置同步读数显示对账状态与偏差数", async () => {
    mockDesktop((cmd: string) => {
      if (cmd === "mcp_list") return [SERVER("docs")];
      if (cmd === "mcp_sync_status") return { ok: false, lastReconciledAt: Date.now() - 3_600_000, drift: [{ name: "docs", agent: "codex", reason: "modified" }] };
      return null;
    });
    render(<Page />);
    await screen.findByText("docs");
    await waitFor(() => expect(screen.getByTestId("mcp-sync-value").getAttribute("data-state")).toBe("drift"));
    expect(screen.getByTestId("mcp-sync-value").getAttribute("data-count")).toBe("1");
  });

  it("无偏差显示正常", async () => {
    mockDesktop((cmd: string) => {
      if (cmd === "mcp_list") return [SERVER("docs")];
      if (cmd === "mcp_sync_status") return { ok: true, lastReconciledAt: null, drift: [] };
      return null;
    });
    render(<Page />);
    await screen.findByText("docs");
    await waitFor(() => expect(screen.getByTestId("mcp-sync-value").getAttribute("data-state")).toBe("ok"));
  });

  it("服务器描述来自 mcp_list.description；四个客户端芯片可点", async () => {
    mockDesktop((cmd: string) => (cmd === "mcp_list" ? [{ ...SERVER("docs"), description: "演示描述 docs" }] : null));
    render(<Page />);
    await screen.findByText("docs");
    expect(screen.getByTestId("mcp-desc-docs").textContent).toBe("演示描述 docs");
    expect(screen.getByTestId("mcp-toggle-docs-gemini-cli")).toBeTruthy();
    expect(screen.getByTestId("mcp-toggle-docs-opencode")).toBeTruthy();
  });
});
