"""Build ../examples/validator_python.wasm from aidog_sdk.py and MicroPython (see ../README.md).

usage: python3 build_wasm.py MICROPYTHON_DIR WASI_SDK_DIR
"""

import pathlib
import shutil
import subprocess
import sys

HERE = pathlib.Path(__file__).resolve().parent
BUILD = HERE / "build"


def run(*args):
    subprocess.run([str(a) for a in args], check=True)


def main(micropython, wasi_sdk):
    shutil.rmtree(BUILD, ignore_errors=True)  # generated headers depend on the config
    BUILD.mkdir()
    run("make", "-C", micropython / "mpy-cross", "-j1")
    mpy = BUILD / "aidog_sdk.mpy"
    run(micropython / "mpy-cross/build/mpy-cross", "-o", mpy, HERE / "aidog_sdk.py")
    data = ",".join(str(b) for b in mpy.read_bytes())
    (BUILD / "sdk_mpy.h").write_text(f"static const unsigned char sdk_mpy[] = {{{data}}};\n")

    # MicroPython's embed port generates the C sources for our configuration.
    shutil.copy(HERE / "wasm/mpconfigport.h", BUILD)
    (BUILD / "Makefile").write_text(
        f"MICROPYTHON_TOP = {micropython}\n"
        "include $(MICROPYTHON_TOP)/ports/embed/embed.mk\n"
    )
    run("make", "-C", BUILD, "-j1")

    package = BUILD / "micropython_embed"
    skip = {"embed_util.c", "mphalport.c", "gchelper_generic.c"}
    sources = sorted(p for p in package.rglob("*.c") if p.name not in skip)
    out = HERE.parent / "examples" / "validator_python.wasm"
    out.parent.mkdir(exist_ok=True)
    run(
        wasi_sdk / "bin/clang", "--target=wasm32-wasip1", "-std=c99", "-Os", "-DNDEBUG",
        "-ffunction-sections", "-fdata-sections", "-nostartfiles",
        "-Wl,--no-entry", "-Wl,--gc-sections", "-Wl,--strip-all",
        "-I", HERE / "wasm/include", "-I", BUILD, "-I", package, "-I", package / "port",
        HERE / "wasm/plugin.c", *sources, "-o", out,
    )
    print(f"{out}: {out.stat().st_size} bytes")


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(*(pathlib.Path(a).resolve() for a in sys.argv[1:]))
