# 中间件插件工具包

Rust、Go、TypeScript（AssemblyScript）、Python 四份工具包，功能相同：匹配文字、固定遮挡、校验号码（`luhn` / `iban` / `cn_id`，空名恒真，未知名恒假）。四份都用 `testcases.json` 做单元测试，并各带一个能编成 WASM 插件的样例。

## 插件接口（ABI 1）

- 导出 `memory`、`alloc(len) -> ptr`、`check_luhn` / `check_iban` / `check_cn_id(ptr, len) -> i64`。
- 返回值高 32 位是结果字符串地址，低 32 位是长度；结果是 `true` 或 `false`。
- 模块不能有任何导入。宿主每次调用新建实例，单次 10 毫秒，内存上限 16 MiB。
- 宿主不调用 `_initialize` / `_start`；需要初始化的运行时要自己处理。
- 样例的输入缓冲区是 128 字节：超长时 `alloc` 返回 0，结果为 `false`（内置校验没有这个长度限制）。

## 单元测试

在仓库根执行：

```sh
cargo test --manifest-path sdk/rust/Cargo.toml
go -C sdk/go test ./...
npm install --prefix sdk/ts && npm test --prefix sdk/ts
python3 -m unittest discover -s sdk/python
```

## 编样例

产物写到 `sdk/examples/`（不进 git）。下面的 `$TOOLS` 是解压外部工具的目录。

| 语言 | 工具（已验证版本） | 下载 |
|---|---|---|
| Rust | rustc 1.100.1 + `wasm32-unknown-unknown` | `rustup target add wasm32-unknown-unknown` |
| Go | TinyGo 0.45.0（配 Go 1.27.5）、Binaryen version_134.a 的 `wasm-opt` | https://github.com/tinygo-org/tinygo/releases 、 https://github.com/WebAssembly/binaryen/releases |
| TypeScript | AssemblyScript 0.28.21、assemblyscript-regex 1.6.4 | `npm install --prefix sdk/ts` |
| Python | MicroPython 1.29.0 源码、wasi-sdk 35.0、make、本机 C 编译器、python3 | https://github.com/micropython/micropython/releases 、 https://github.com/WebAssembly/wasi-sdk/releases |

```sh
mkdir -p sdk/examples

# Rust
cargo build --manifest-path sdk/rust/Cargo.toml --release --target wasm32-unknown-unknown --example validator_guest
cp sdk/rust/target/wasm32-unknown-unknown/release/examples/validator_guest.wasm sdk/examples/validator_rust.wasm

# Go（-o 要写绝对路径，因为 -C 会切换目录）
WASMOPT=$TOOLS/binaryen-version_134.a/bin/wasm-opt \
  $TOOLS/tinygo/bin/tinygo build -C sdk/go -target=wasm-unknown -no-debug -opt=z -o "$PWD/sdk/examples/validator_go.wasm" ./example

# TypeScript
npm run build --prefix sdk/ts

# Python
python3 sdk/python/build_wasm.py $TOOLS/micropython-1.29.0 $TOOLS/wasi-sdk-35.0-arm64-macos
```

然后用宿主的加载与调用路径跑共享用例（没编出来的样例会跳过）：

```sh
go test -count=1 -run TestSDKExamples -v ./internal/plugin/
```

## 各语言要注意的地方

- **Go**：Go 自带编译器的 wasip1 产物带 10 个 WASI 导入，宿主拒绝加载（`InvalidModule("imports are not supported")`），所以用 TinyGo 的 `wasm-unknown` 目标。该目标实例化时不做初始化，样例在 `alloc` 里调用 `_initialize`。
- **TypeScript**：匹配用 assemblyscript-regex，只支持 JavaScript 正则的一部分。它按旧版 asc 编写，`fix-regex.mjs` 在安装后给三个字段补 `!`。
- **Python**：MicroPython 的 `re` 不支持 `{m,n}` 和 `\b`；WASM 样例没有打开 `re`，只能用校验。WASM 里没有 `setjmp`，Python 抛出的异常会让这次调用直接 trap，`try` 接不住。
- 四种语言的正则语法各不相同（例如 `\d` 在 Rust 和 Python 里包含非 ASCII 数字，在 Go 里只含 ASCII），跨语言复用的规则要写显式字符组。
