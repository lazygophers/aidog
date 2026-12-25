// Runs the shared cases against the library compiled by asc (npm test).
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { mask, matches, validate } from "./build/test.js";

const cases = JSON.parse(readFileSync(new URL("../testcases.json", import.meta.url)));
for (const key of ["validate", "match", "mask"]) assert(cases[key].length > 0, key);

for (const c of cases.validate) assert.equal(!!validate(c.name, c.input), c.valid, JSON.stringify(c));
for (const c of cases.match) assert.equal(!!matches(c.pattern, c.text), c.match, JSON.stringify(c));
for (const c of cases.mask) assert.equal(mask(c.pattern, c.text, c.replacement), c.want, JSON.stringify(c));

console.log(`ok: ${cases.validate.length} validate, ${cases.match.length} match, ${cases.mask.length} mask`);
