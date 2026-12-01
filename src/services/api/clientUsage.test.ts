import { describe, it, expect, vi, beforeEach } from "vitest";

const hoisted = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock("../transport", () => ({ invoke: hoisted.invoke }));

import { clientUsageApi } from "./clientUsage";

beforeEach(() => {
  hoisted.invoke.mockReset();
  hoisted.invoke.mockResolvedValue("ok");
});

function lastCall(): [string, unknown] {
  return hoisted.invoke.mock.calls.at(-1) as [string, unknown];
}

describe("clientUsageApi", () => {
  it("每个方法转发正确的命令名与参数，并透传结果", async () => {
    const consent = { asked: true, enabled: { claude_code: true } };
    const cases: Array<[() => unknown, string, unknown]> = [
      [() => clientUsageApi.consentGet(), "client_usage_consent_get", undefined],
      [() => clientUsageApi.consentSet(consent), "client_usage_consent_set", { consent }],
      [() => clientUsageApi.status(), "client_usage_status", undefined],
      [() => clientUsageApi.summary(1, 2), "client_usage_summary", { fromMs: 1, toMs: 2, clientCode: undefined }],
      [() => clientUsageApi.summary(1, 2, "claude_code"), "client_usage_summary", { fromMs: 1, toMs: 2, clientCode: "claude_code" }],
      [() => clientUsageApi.trend(1, 2), "client_usage_trend", { fromMs: 1, toMs: 2, clientCode: undefined }],
      [() => clientUsageApi.trend(1, 2, "codex"), "client_usage_trend", { fromMs: 1, toMs: 2, clientCode: "codex" }],
      [() => clientUsageApi.byModel(1, 2), "client_usage_by_model", { fromMs: 1, toMs: 2, clientCode: undefined }],
      [() => clientUsageApi.byModel(1, 2, "codex"), "client_usage_by_model", { fromMs: 1, toMs: 2, clientCode: "codex" }],
      [() => clientUsageApi.sessions(1, 2), "client_usage_sessions", { fromMs: 1, toMs: 2, clientCode: undefined, limit: undefined }],
      [() => clientUsageApi.sessions(1, 2, "codex", 50), "client_usage_sessions", { fromMs: 1, toMs: 2, clientCode: "codex", limit: 50 }],
      [() => clientUsageApi.sessionDetail("codex", "s1"), "client_usage_session_detail", { clientCode: "codex", sessionId: "s1", part: undefined }],
      [() => clientUsageApi.sessionDetail("codex", "s1", "points"), "client_usage_session_detail", { clientCode: "codex", sessionId: "s1", part: "points" }],
      [() => clientUsageApi.sessionHide("codex", "s1"), "client_usage_session_hide", { clientCode: "codex", sessionId: "s1" }],
      [() => clientUsageApi.sessionUnhide("codex", "s1"), "client_usage_session_unhide", { clientCode: "codex", sessionId: "s1" }],
      [() => clientUsageApi.hiddenSessions(), "client_usage_hidden_sessions", { fromMs: undefined, toMs: undefined }],
      [() => clientUsageApi.hiddenSessions(1, 2), "client_usage_hidden_sessions", { fromMs: 1, toMs: 2 }],
      [() => clientUsageApi.sessionStates(["s1", "s2"]), "client_usage_session_states", { clientCode: undefined, sessionIds: ["s1", "s2"] }],
      [() => clientUsageApi.sessionStates(["s1"], "codex"), "client_usage_session_states", { clientCode: "codex", sessionIds: ["s1"] }],
      [() => clientUsageApi.sessionResume("codex", "s1", "/w"), "session_resume", { clientCode: "codex", sessionId: "s1", workdir: "/w" }],
      [() => clientUsageApi.sessionCarry("codex", "s1", "/w", "claude_code"), "session_carry", { clientCode: "codex", sessionId: "s1", workdir: "/w", targetClient: "claude_code" }],
      [() => clientUsageApi.installedClients(), "session_installed_clients", undefined],
      [() => clientUsageApi.refresh(), "client_usage_refresh", undefined],
      [() => clientUsageApi.retentionGet(), "client_usage_retention_get", undefined],
      [() => clientUsageApi.retentionSet(30), "client_usage_retention_set", { days: 30 }],
      [() => clientUsageApi.transcriptConsentGet(), "client_usage_transcript_consent_get", undefined],
      [() => clientUsageApi.transcriptConsentSet(true), "client_usage_transcript_consent_set", { enabled: true }],
    ];
    for (const [fn, cmd, args] of cases) {
      await expect(fn()).resolves.toBe("ok");
      const [c, a] = lastCall();
      expect(c).toBe(cmd);
      expect(a).toEqual(args);
    }
    expect(hoisted.invoke).toHaveBeenCalledTimes(cases.length);
  });

  it("拒绝时错误原样抛出", async () => {
    hoisted.invoke.mockRejectedValue(new Error("boom"));
    await expect(clientUsageApi.status()).rejects.toThrow("boom");
  });
});
