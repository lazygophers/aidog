#!/usr/bin/env node
// 纯 node 的 minisign 验签（对照 aidog_plugin::verify_signature）。
// 用法：node scripts/verify-plugin-signature.mjs <package.json> <package.sig> <pubkey-file-base64>
// 第三参数是 minisign 公钥文件全文的 base64（同 signature.rs::UPDATER_RPK_B64）；也可传 "official" 取该常量。
// 退出码 0 = 验签通过，1 = 失败。
import { readFileSync } from 'node:fs';
import { createHash, createPublicKey, verify } from 'node:crypto';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const [pkgFile, sigFile, pk] = process.argv.slice(2);
if (!pkgFile || !sigFile || !pk) {
  console.error('usage: verify-plugin-signature.mjs <package.json> <package.sig> <pubkey-b64|official>');
  process.exit(2);
}
let pkB64 = pk;
if (pk === 'official') {
  const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
  const src = readFileSync(join(root, 'src-tauri/crates/aidog_plugin/src/signature.rs'), 'utf8');
  pkB64 = src.match(/UPDATER_RPK_B64: &str = "([^"]+)"/)[1];
}
const fail = (m) => { console.error(`FAIL: ${m}`); process.exit(1); };

const pubLines = Buffer.from(pkB64.trim(), 'base64').toString('utf8').trim().split('\n');
const pub = Buffer.from(pubLines[1].trim(), 'base64'); // "Ed" + keyid(8) + key(32)
if (pub.length !== 42 || pub.toString('latin1', 0, 2) !== 'Ed') fail('bad public key');
const sigLines = readFileSync(sigFile, 'utf8').trim().split('\n');
if (sigLines.length < 4) fail('malformed signature');
const sig = Buffer.from(sigLines[1].trim(), 'base64'); // alg(2) + keyid(8) + sig(64)
const trusted = sigLines[2].replace(/^trusted comment: ?/, '');
const gsig = Buffer.from(sigLines[3].trim(), 'base64');
if (sig.length !== 74) fail('bad signature length');
const alg = sig.toString('latin1', 0, 2);
if (!sig.subarray(2, 10).equals(pub.subarray(2, 10))) fail('key id mismatch');

const key = createPublicKey({
  key: Buffer.concat([Buffer.from('302a300506032b6570032100', 'hex'), pub.subarray(10)]),
  format: 'der', type: 'spki',
});
const data = readFileSync(pkgFile);
const msg = alg === 'ED' ? createHash('blake2b512').update(data).digest() : alg === 'Ed' ? data : null;
if (!msg) fail(`unknown algorithm ${alg}`);
const body = sig.subarray(10);
if (!verify(null, msg, key, body)) fail('file signature invalid');
if (!verify(null, Buffer.concat([body, Buffer.from(trusted, 'utf8')]), key, gsig)) fail('global signature invalid');
console.log(`OK (${alg})`);
