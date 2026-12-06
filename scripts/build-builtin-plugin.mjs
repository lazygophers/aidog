#!/usr/bin/env node
// 从 registry 的智谱四个平台生成内置插件包清单 src-tauri/defaults/builtin-plugins/zhipu/package.json。
// 用法：node scripts/build-builtin-plugin.mjs [--check]
//   无参：写文件；--check：与已提交文件不一致则退出码 1。
// registry 目录删除后（ticket 03）package.json 即真值源，直接编辑并重新签名，不再运行本脚本。
import { readdirSync, readFileSync, writeFileSync, mkdirSync, existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const registry = join(root, 'src-tauri/defaults/registry/platforms');
const out = join(root, 'src-tauri/defaults/builtin-plugins/zhipu/package.json');
const CODES = ['glm', 'glm_coding', 'glm_en', 'glm_coding_en'];
const VERSION = '1.0.0';

// 超出安全整数的整数字面量经 JS number 往返会丢精度，直接拒绝。
const readJson = (p) =>
  JSON.parse(readFileSync(p, 'utf8'), (_k, v) => {
    if (typeof v === 'number' && (!Number.isFinite(v) || (Number.isInteger(v) && !Number.isSafeInteger(v)))) {
      throw new Error(`unsafe number in ${p}`);
    }
    return v;
  });

const l10n = (zh, en, ar, fr, de, ru, ja, es) => ({
  'zh-Hans': zh, 'en-US': en, 'ar-SA': ar, 'fr-FR': fr, 'de-DE': de, 'ru-RU': ru, 'ja-JP': ja, 'es-ES': es,
});

const name = l10n('智谱 GLM', 'Zhipu GLM', 'Zhipu GLM', 'Zhipu GLM', 'Zhipu GLM', 'Zhipu GLM', '智譜 GLM', 'Zhipu GLM');
const description = l10n(
  '智谱 GLM 官方内置平台（BigModel 与 Z.ai，标准版与 Coding Plan）',
  'Official built-in Zhipu GLM platforms (BigModel and Z.ai, standard and Coding Plan)',
  'منصات Zhipu GLM الرسمية المدمجة (BigModel وZ.ai، النسخة القياسية وخطة Coding Plan)',
  'Plateformes Zhipu GLM officielles intégrées (BigModel et Z.ai, standard et Coding Plan)',
  'Offizielle integrierte Zhipu-GLM-Plattformen (BigModel und Z.ai, Standard und Coding Plan)',
  'Официальные встроенные платформы Zhipu GLM (BigModel и Z.ai, стандартный тариф и Coding Plan)',
  '智譜 GLM 公式内蔵プラットフォーム（BigModel と Z.ai、標準版と Coding Plan）',
  'Plataformas oficiales integradas de Zhipu GLM (BigModel y Z.ai, estándar y Coding Plan)',
);
const author = l10n('AiDog', 'AiDog', 'AiDog', 'AiDog', 'AiDog', 'AiDog', 'AiDog', 'AiDog');

function build() {
  const entries = CODES.map((code) => {
    const dir = join(registry, code);
    const preset = readJson(join(dir, 'platform.json'));
    const modelsDir = join(dir, 'models');
    const models = existsSync(modelsDir)
      ? readdirSync(modelsDir).filter((f) => f.endsWith('.json')).sort().map((f) => readJson(join(modelsDir, f)))
      : [];
    return { id: code, kind: 'platform', version: VERSION, code, preset, models };
  });
  const aidog = readFileSync(join(root, '.version'), 'utf8').trim();
  const pkg = {
    id: 'zhipu', name, version: VERSION, author, description,
    engines: { aidog: `>=${aidog}` }, permissions: [], entries,
  };
  return JSON.stringify(pkg, null, 2) + '\n';
}

const text = build();
if (process.argv.includes('--check')) {
  const cur = existsSync(out) ? readFileSync(out, 'utf8') : null;
  if (cur !== text) {
    console.error(`${out} 与 registry 生成结果不一致`);
    process.exit(1);
  }
  console.log('ok');
} else {
  mkdirSync(dirname(out), { recursive: true });
  writeFileSync(out, text);
  console.log(`wrote ${out} (${text.length} bytes)`);
}
