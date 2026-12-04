#!/usr/bin/env node
// Prepare unsigned catalog candidates. Signing and signature verification are release gates.
import { createHash } from 'node:crypto';
import { mkdir, readFile, readdir, writeFile } from 'node:fs/promises';
import { join, resolve, sep } from 'node:path';

const usage = 'Usage: node scripts/prepare-platform-catalog.mjs <migration-directory> <empty-output-directory>';
const slug = /^[a-z0-9][a-z0-9_-]*$/;
const versionPattern = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;

async function main() {
  const [input, output, ...extra] = process.argv.slice(2);
  if (!input || !output || extra.length) throw new Error(usage);
  const source = resolve(input);
  const target = resolve(output);
  if (target === source || target.startsWith(source + sep) || source.startsWith(target + sep)) {
    throw new Error('Input and output must be separate directories');
  }
  const codes = (await readdir(source, { withFileTypes: true })).sort((a, b) => a.name.localeCompare(b.name, 'en'));
  if (!codes.length || codes.some((entry) => !entry.isDirectory() || !slug.test(entry.name))) {
    throw new Error('Input must contain platform package directories');
  }
  await mkdir(target, { recursive: true });
  if ((await readdir(target)).length) throw new Error('Output directory must be empty');
  const entries = [];
  for (const { name: code } of codes) {
    const dir = join(source, code);
    const files = await readdir(dir, { withFileTypes: true });
    if (files.length !== 1 || files[0].name !== 'package.json' || !files[0].isFile()) {
      throw new Error(`Unexpected package files: ${code}`);
    }
    const bytes = await readFile(join(dir, 'package.json'));
    const pkg = JSON.parse(bytes.toString('utf8'));
    if (pkg.id !== code || typeof pkg.version !== 'string' || !versionPattern.test(pkg.version)) {
      throw new Error(`Invalid package identity: ${code}`);
    }
    const path = `packages/${code}/${pkg.version}`;
    await mkdir(join(target, path), { recursive: true });
    await writeFile(join(target, path, 'package.json'), bytes, { flag: 'wx' });
    entries.push({ id: code, version: pkg.version, url: `${path}/package.json`, signature_url: `${path}/package.sig`, sha256: createHash('sha256').update(bytes).digest('hex') });
  }
  await writeFile(join(target, 'index.json'), `${JSON.stringify(entries, null, 2)}\n`, { flag: 'wx' });
  console.log(`Prepared ${entries.length} unsigned catalog candidates; signature verification is required before publication.`);
}

main().catch((error) => { console.error(error.message); process.exitCode = 1; });
