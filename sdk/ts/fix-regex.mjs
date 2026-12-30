// assemblyscript-regex 1.6.4 predates asc's strict field checks: mark three fields as
// assigned later, so it compiles with the pinned asc. Runs after npm install.
import { readFileSync, writeFileSync } from "node:fs";

const fixes = {
  "nfa/matcher.ts": ["static _flags: Flags;"],
  "regexp.ts": ["private flags: Flags;", "private groupMarkers: GroupStartMarkerState[];"],
};
for (const [file, lines] of Object.entries(fixes)) {
  const url = new URL(`./node_modules/assemblyscript-regex/assembly/${file}`, import.meta.url);
  let source = readFileSync(url, "utf8");
  for (const line of lines) {
    const fixed = line.replace(":", "!:");
    if (source.includes(fixed)) continue;
    if (!source.includes(line)) throw new Error(`${file}: ${line} not found`);
    source = source.replace(line, fixed);
  }
  writeFileSync(url, source);
}
