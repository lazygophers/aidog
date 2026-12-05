#!/usr/bin/env node
// Generate unsigned package.json inputs for the existing official signing process.
// Usage: node scripts/migrate-platform-packages.mjs generate|check <output-directory> <package-version> [source-checkout]
import { deepStrictEqual } from 'node:assert/strict';
import { readdir, readFile, mkdir, writeFile } from 'node:fs/promises';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const usage = 'Usage: node scripts/migrate-platform-packages.mjs generate|check <output-directory> <package-version> [source-checkout]';
const retained = new Set(['openai', 'anthropic', 'claude_code', 'codex', 'magpie', 'glm', 'kimi', 'minimax', 'deepseek', 'newapi', 'passthrough']);
const slug = /^[a-z0-9][a-z0-9_-]*$/;
const json = async (path) => JSON.parse(await readFile(path, 'utf8'), (_key, value) => {
  if (typeof value === 'number' && (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))) {
    throw new Error(`Unsafe number in ${path}`);
  }
  return value;
});

function inside(base, path) {
  const result = resolve(base, path);
  const rel = relative(base, result);
  if (!rel || rel === '..' || rel.startsWith(`..${sep}`) || isAbsolute(rel)) throw new Error(`Invalid path: ${path}`);
  return result;
}

async function files(dir, prefix = '') {
  const result = [];
  for (const entry of await readdir(join(dir, prefix), { withFileTypes: true })) {
    const name = join(prefix, entry.name);
    if (entry.isDirectory()) result.push(...await files(dir, name));
    else if (entry.isFile() && name.endsWith('.json')) result.push(name.split(sep).join('/'));
    else throw new Error(`Unexpected registry entry: ${join(dir, name)}`);
  }
  return result.sort();
}

async function source(version, sourceRoot) {
  const registry = join(sourceRoot, 'src-tauri/defaults/registry');
  const index = await json(join(registry, 'index.json'));
  const host = (await readFile(join(sourceRoot, '.version'), 'utf8')).trim();
  if (!/^\d+\.\d+\.\d+$/.test(host)) throw new Error('Invalid host version');
  const codes = new Set();
  const packages = [];
  for (const platform of index.platforms) {
    const { code, name, platform_file: platformFile, models_dir: modelsDir, models: modelFiles } = platform;
    if (!slug.test(code) || codes.has(code)) throw new Error(`Invalid or duplicate platform: ${code}`);
    codes.add(code);
    if (retained.has(code)) continue;
    if (!Array.isArray(modelFiles) || new Set(modelFiles).size !== modelFiles.length) throw new Error(`Invalid model list: ${code}`);
    const dir = inside(registry, modelsDir);
    const actualFiles = await files(dir).catch((error) => {
      if (error.code === 'ENOENT' && modelFiles.length === 0) return [];
      throw error;
    });
    deepStrictEqual(actualFiles, [...modelFiles].sort(), `Model file list differs: ${code}`);
    const preset = await json(inside(registry, platformFile));
    if (!preset.name || !preset.endpoints) throw new Error(`Invalid preset: ${code}`);
    const models = [];
    const ids = new Set();
    for (const file of [...modelFiles].sort()) {
      const model = await json(inside(dir, file));
      if (typeof model.model_id !== 'string' || !model.model_id.trim() || ids.has(model.model_id)) throw new Error(`Invalid model id: ${code}/${file}`);
      ids.add(model.model_id);
      models.push(model);
    }
    const pkg = { id: code, name, version, author: 'AiDog', description: `${name} platform`, engines: { aidog: `>=${host}` }, permissions: [], entries: [{ id: code, kind: 'platform', version, code, preset, models }] };
    packages.push({ code, pkg, preset, models });
  }
  for (const code of retained) if (!codes.has(code)) throw new Error(`Missing retained platform: ${code}`);
  return packages.sort((a, b) => a.code < b.code ? -1 : a.code > b.code ? 1 : 0);
}

async function main() {
  const [mode, output, version, sourceCheckout = root, ...extra] = process.argv.slice(2);
  if (!['generate', 'check'].includes(mode) || !output || !version || !/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(version) || extra.length) throw new Error(usage);
  const target = resolve(output);
  const packages = await source(version, resolve(sourceCheckout));
  if (packages.length === 0) throw new Error('Source checkout has no platforms to migrate');
  if (mode === 'generate') {
    await mkdir(target, { recursive: true });
    if ((await readdir(target)).length) throw new Error('Output directory must be empty');
    for (const { code, pkg } of packages) {
      const dir = join(target, code);
      await mkdir(dir);
      await writeFile(join(dir, 'package.json'), `${JSON.stringify(pkg, null, 2)}\n`, { flag: 'wx' });
    }
  } else {
    deepStrictEqual((await readdir(target)).sort(), packages.map(({ code }) => code).sort(), 'Package directory list differs');
    for (const { code, pkg, preset, models } of packages) {
      const dir = join(target, code);
      deepStrictEqual(await readdir(dir), ['package.json'], `Unexpected package files: ${code}`);
      const bytes = await readFile(join(dir, 'package.json'), 'utf8');
      const actual = JSON.parse(bytes);
      deepStrictEqual(actual.entries[0].preset, preset, `Preset differs: ${code}`);
      deepStrictEqual(actual.entries[0].models, models, `Models differ: ${code}`);
      deepStrictEqual(actual, pkg, `Package differs: ${code}`);
      if (bytes !== `${JSON.stringify(pkg, null, 2)}\n`) throw new Error(`Non-deterministic package bytes: ${code}`);
    }
  }
  console.log(`${mode}: ${packages.length} unsigned platform packages`);
}

main().catch((error) => { console.error(error); process.exitCode = 1; });
