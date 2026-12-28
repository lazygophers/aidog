import test from "node:test";
import assert from "node:assert/strict";
import { diffCatalog } from "./check-api-catalog.mjs";
import { parseCommands } from "./lib/rpc-table.mjs";

const table = new Map(parseCommands('query("a", f) mutate("b", f) forbidden("c", true)').map((c) => [c.name, c]));
const rows = [...table.values()];

test("一致时无错误", () => {
  assert.deepEqual(diffCatalog(rows, table, []), []);
});

test("缺失、多余、性质不一致都报出", () => {
  const bad = [{ ...rows[0], kind: "mutating" }, rows[1], { name: "d" }];
  assert.equal(diffCatalog(bad, table, []).length, 3);
});
