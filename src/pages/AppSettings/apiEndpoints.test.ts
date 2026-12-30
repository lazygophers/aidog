import { describe, expect, it } from "vitest";
import { paramsSkeleton } from "./apiEndpoints";

describe("paramsSkeleton", () => {
  it("fills a sample value per TS type string", () => {
    const types = ["string", "number", "boolean", "string[]", "[string, string][] | null", "number | null", "Record<string, number>", "unknown", "StatsQuery"];
    const body = JSON.parse(paramsSkeleton(types.map((type, i) => ({ name: `p${i}`, type }))));
    expect(Object.values(body)).toEqual(["", 0, false, [], null, null, {}, {}, {}]);
  });
});
