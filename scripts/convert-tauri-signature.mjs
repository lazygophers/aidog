#!/usr/bin/env node
// 把 `tauri signer sign` 产出的 .sig（minisign 签名文本整体再 base64）转成 aidog_plugin 验签用的
// minisign 文本 package.sig。用法：node scripts/convert-tauri-signature.mjs <tauri .sig> <out package.sig>
import { readFileSync, writeFileSync } from 'node:fs';

const [inFile, outFile] = process.argv.slice(2);
if (!inFile || !outFile) {
  console.error('usage: convert-tauri-signature.mjs <tauri-signer-output-file> <out package.sig>');
  process.exit(2);
}
const text = Buffer.from(readFileSync(inFile, 'utf8').trim(), 'base64').toString('utf8');
const lines = text.trimEnd().split('\n');
if (lines.length !== 4 || !lines[0].startsWith('untrusted comment:') || !lines[2].startsWith('trusted comment:')) {
  console.error('input is not base64 of a 4-line minisign signature');
  process.exit(1);
}
writeFileSync(outFile, lines.join('\n') + '\n');
console.log(`wrote ${outFile}`);
