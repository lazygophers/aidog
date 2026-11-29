import { describe, it, expect } from "vitest";
import {
  parseEstCodingPlan, parseRateLimit, rateLimitRatio, autoCategorize,
} from "./autoCategorize";

describe("parseEstCodingPlan", () => {
  it("parses tiers + level", () => {
    const r = parseEstCodingPlan(JSON.stringify({ tiers: [{ name: "t1" }], level: "gold" }));
    expect(r?.tiers).toHaveLength(1);
    expect(r?.level).toBe("gold");
  });

  it("returns null for empty / blank / invalid / non-array tiers", () => {
    expect(parseEstCodingPlan("")).toBeNull();
    expect(parseEstCodingPlan("  ")).toBeNull();
    expect(parseEstCodingPlan("not-json")).toBeNull();
    expect(parseEstCodingPlan(JSON.stringify({ tiers: "x" }))).toBeNull();
  });

  it("defaults missing level to null", () => {
    expect(parseEstCodingPlan('{"tiers":[]}')?.level).toBeNull();
  });
});

describe("parseRateLimit", () => {
  it("parses a snapshot", () => {
    const r = parseRateLimit(JSON.stringify({ vendor: "anthropic", requests_remaining: 3 }));
    expect(r?.vendor).toBe("anthropic");
    expect(r?.requests_remaining).toBe(3);
  });

  it("returns null for empty / invalid / non-string vendor", () => {
    expect(parseRateLimit("")).toBeNull();
    expect(parseRateLimit("  ")).toBeNull();
    expect(parseRateLimit("nope")).toBeNull();
    expect(parseRateLimit(JSON.stringify({ vendor: 42 }))).toBeNull();
  });
});

describe("rateLimitRatio", () => {
  it("null when no dim has remaining+limit", () => {
    expect(rateLimitRatio({ vendor: "x", observed_at: 0 })).toBeNull();
    expect(rateLimitRatio({ vendor: "x", requests_remaining: 1, observed_at: 0 })).toBeNull();
    expect(rateLimitRatio({ vendor: "x", requests_remaining: 1, requests_limit: 0, observed_at: 0 })).toBeNull();
  });

  it("takes the tightest dimension", () => {
    expect(rateLimitRatio({
      vendor: "x", requests_remaining: 5, requests_limit: 10,
      tokens_remaining: 1, tokens_limit: 100, observed_at: 0,
    })).toBe(0.01);
  });

  it("single dimension ratio", () => {
    expect(rateLimitRatio({ vendor: "x", tokens_remaining: 3, tokens_limit: 4, observed_at: 0 })).toBe(0.75);
  });
});

describe("autoCategorize", () => {
  it("assigns by pattern, first match wins, no double-assign", () => {
    const r = autoCategorize([
      "claude-opus-4", "claude-sonnet-4", "claude-haiku-3",
      "fable-x", "gpt-5", "gpt-5-mini",
    ]);
    expect(r.opus).toBe("claude-opus-4");
    expect(r.sonnet).toBe("claude-sonnet-4");
    expect(r.haiku).toBe("claude-haiku-3");
    expect(r.fable).toBe("fable-x");
    expect(r.gpt).toBe("gpt-5"); // mini 模式被排除
    expect(r.default).toBe("gpt-5-mini"); // 首个未分配回落 default
    expect(r.jev).toBe("");
  });

  it("default falls back to modelIds[0] when everything matched", () => {
    const r = autoCategorize(["claude-opus-4"]);
    expect(r.default).toBe("claude-opus-4");
  });

  it("empty list keeps empty slots", () => {
    const r = autoCategorize([]);
    expect(r.default).toBe("");
  });
});
