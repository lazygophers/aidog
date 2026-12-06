// 把 plugins/*/package.json 展开成 registry 目录布局（platforms/<code>/platform.json + models/*.json + index.json + schema/）。
// 平台数据已从编译期 registry 迁入插件包；check-plugin-registry.mjs 与 registry 脚本的测试夹具共用本展开逻辑。
import { cpSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const root = join(scriptDir, "..");
const pluginsDir = join(root, "plugins");
const realRegistry = join(root, "src-tauri", "defaults", "registry");

/** 展开到已存在的空目录 outDir，返回 outDir。skipPackages：不展开的包 id。 */
export function explodePluginRegistry(outDir, { skipPackages = [] } = {}) {
  cpSync(join(realRegistry, "schema"), join(outDir, "schema"), { recursive: true });
  const index = JSON.parse(readFileSync(join(realRegistry, "index.json"), "utf8"));
  const platforms = [];
  for (const id of readdirSync(pluginsDir).sort()) {
    if (skipPackages.includes(id)) continue;
    const file = join(pluginsDir, id, "package.json");
    if (!existsSync(file)) continue;
    const pkg = JSON.parse(readFileSync(file, "utf8"));
    for (const entry of pkg.entries ?? []) {
      if (entry.kind !== "platform") continue;
      const code = entry.code;
      const pdir = join(outDir, "platforms", code);
      mkdirSync(join(pdir, "models"), { recursive: true });
      writeFileSync(join(pdir, "platform.json"), JSON.stringify(entry.preset, null, 2) + "\n");
      // 文件名只求唯一（真值是文件内 model_id）；目录段统一小写：大小写不敏感文件系统会把只差大小写的
      // 目录合并，登记路径须与磁盘一致；只差大小写的 id 加 ~N 后缀。
      const used = new Set();
      const files = [];
      for (const model of entry.models ?? []) {
        const slash = model.model_id.lastIndexOf("/");
        const base = slash < 0 ? model.model_id : model.model_id.slice(slash + 1);
        const dir = slash < 0 ? "" : model.model_id.slice(0, slash).toLowerCase() + "/";
        let rel = dir + base;
        let n = 1;
        while (used.has(rel.toLowerCase())) rel = `${dir}${base}~${n++}`;
        used.add(rel.toLowerCase());
        const target = join(pdir, "models", `${rel}.json`);
        mkdirSync(dirname(target), { recursive: true });
        writeFileSync(target, JSON.stringify(model, null, 2) + "\n");
        files.push(`${rel}.json`);
      }
      platforms.push({
        code,
        name: entry.preset?.name?.["en-US"] ?? code,
        platform_file: `platforms/${code}/platform.json`,
        models_dir: `platforms/${code}/models`,
        models: files,
      });
    }
  }
  platforms.sort((a, b) => a.code.localeCompare(b.code));
  writeFileSync(
    join(outDir, "index.json"),
    JSON.stringify({ last_updated: index.last_updated, platforms, pricing_only: [] }, null, 2) + "\n",
  );
  return outDir;
}
