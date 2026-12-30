// 前端 invoke 的每个命令名，管理接口命令表（internal/mgmt）里必须都有。
//
// 传输层分流后，浏览器形态把 `invoke(name, args)` 打到 `POST /api/rpc/<name>`。
// 名字不在命令表里则只有浏览器形态 404，桌面形态照常工作，需要静态检查。
// 反向差集（命令表有、前端不调用）是正常的。
//
//   yarn check:rpc
import { readdirSync, readFileSync, statSync } from "fs";
import { join } from "path";
import { readRpcTable } from "./lib/rpc-table.mjs";

const SRC_DIRS = ["src"];

const rpcNames = new Set(readRpcTable().keys());

// ── 前端 invoke 的命令名 ──
// `invoke<T>("cmd"` / `invoke("cmd"` / `desktopInvoke(...)`。命令名一律是字面量；出现变量名时这里抓不到，
// 评审时能一眼看见 invoke 后面不是字符串。
const CALL = /\b(?:invoke|desktopInvoke)\s*(?:<[^(]*?>)?\s*\(\s*"([a-z0-9_]+)"/g;

function walk(dir, out = []) {
  for (const entry of readdirSync(dir)) {
    const p = join(dir, entry);
    if (statSync(p).isDirectory()) walk(p, out);
    else if (/\.tsx?$/.test(p) && !/\.(test|spec)\.tsx?$/.test(p)) out.push(p);
  }
  return out;
}

const feNames = new Map(); // 命令名 → 首个调用点
for (const dir of SRC_DIRS) {
  for (const file of walk(dir)) {
    for (const m of readFileSync(file, "utf8").matchAll(CALL)) {
      if (!feNames.has(m[1])) feNames.set(m[1], file);
    }
  }
}

// 故意不登记命令表的命令（每项一行 + 原因）。
const ALLOW = new Map([
  // 弹宿主机管理员验证窗并返回数据库主密钥：不经 HTTP 暴露
  ["db_master_key_reveal", "显示主密钥：仅桌面外壳（internal/desktop），禁经 HTTP 暴露"],
  // 内核更新路由只在内核进程实现（internal/kernel/update.go），浏览器形态同源命中
  ["kernel_update_status", "内核专属路由"],
  ["kernel_update_check", "内核专属路由"],
  ["kernel_update_download", "内核专属路由"],
  ["kernel_update_install", "内核专属路由"],
  ["kernel_update_confirm", "内核专属路由"],
  // 桌面更新收尾：排空桌面进程内的网关后重启，浏览器形态不发起桌面更新
  ["update_begin_drain", "桌面更新收尾：排空本地网关，仅桌面外壳"],
  ["update_abort_drain", "桌面更新收尾：解除排空，仅桌面外壳"],
  ["update_relaunch_when_drained", "桌面更新收尾：在途清零后重启，仅桌面外壳"],
  // 页面与桌面外壳之间的命令（services/desktop.ts）
  ["desktop_dialog_open", "仅桌面外壳实现"],
  ["desktop_dialog_save", "仅桌面外壳实现"],
  ["desktop_clipboard_read", "仅桌面外壳实现"],
  ["desktop_clipboard_write", "仅桌面外壳实现"],
  ["desktop_open_url", "仅桌面外壳实现"],
  ["desktop_open_path", "仅桌面外壳实现"],
  ["desktop_reveal", "仅桌面外壳实现"],
  ["desktop_notify", "仅桌面外壳实现"],
  ["desktop_restart", "仅桌面外壳实现"],
  ["desktop_quit", "仅桌面外壳实现"],
  ["desktop_app_version", "仅桌面外壳实现"],
  ["desktop_home_dir", "仅桌面外壳实现"],
  ["desktop_window_get", "仅桌面外壳实现"],
  ["desktop_window_set", "仅桌面外壳实现"],
  ["desktop_window_destroy", "仅桌面外壳实现"],
  ["desktop_emit", "仅桌面外壳实现"],
  ["desktop_close_guard", "仅桌面外壳实现"],
  ["desktop_update_check", "仅桌面外壳实现"],
  ["desktop_update_download", "仅桌面外壳实现"],
  ["desktop_update_install", "仅桌面外壳实现"],
]);

const missing = [...feNames].filter(([name]) => !rpcNames.has(name) && !ALLOW.has(name));
const skipped = [...feNames].filter(([name]) => !rpcNames.has(name) && ALLOW.has(name));

console.log(`前端 invoke ${feNames.size} 个命令；管理接口命令表 登记 ${rpcNames.size} 个；白名单跳过 ${skipped.length} 个`);
for (const [name] of skipped) console.log(`   白名单 ${name}：${ALLOW.get(name)}`);
if (missing.length > 0) {
  console.error(`❌ 以下命令前端会调、管理接口命令表里没有（浏览器形态会 404）：`);
  for (const [name, file] of missing) console.error(`   ${name}  ← ${file}`);
  process.exit(1);
}
console.log("✅ 前端调得到的命令，管理接口命令表里全都有");
