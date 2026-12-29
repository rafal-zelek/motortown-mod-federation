"""Lua 5.4 host fixtures; optionally exercise an actual built Companion payload."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from lupa.lua54 import LuaRuntime

SCRIPTS = Path(__file__).resolve().parents[1] / "lua"
TESTS = Path(__file__).resolve().parent


def execute(name, *arguments):
    runtime = LuaRuntime()
    runtime.globals().arg = runtime.table_from([str(value) for value in arguments])
    runtime.execute((TESTS / name).read_text())


def settings(root, name):
    (root / "mtmod/config").mkdir(parents=True, exist_ok=True)
    (root / f"mtmod/config/{name}.json").write_text(json.dumps({
        "features": {"resume": False, "auto_repair": True},
        "config": {"auto_repair": {"threshold": 0.2}},
    }))
    (root / "mtmod/control").mkdir(parents=True)


def native_fixture(root):
    name = "fixture.sampler"
    mod = root / "mtmod/mods" / name
    (mod / "Scripts").mkdir(parents=True)
    (mod / "native").mkdir()
    settings(root, name)
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
        "native_reload": {"contract": "stateless-sampler-v1", "symbol": "mt_production_sample"},
    }))
    (mod / "Scripts/main.lua").write_text('''local sample=assert(package.loadlib(
    mtmod_context.mod_root.."/native/sample.dll","mt_production_sample"))
LoopInGameThreadWithDelay(10,sample)
''')
    for label, symbol in (("first", "mt_production_sample"), ("second", "mt_production_sample"), ("bad", "wrong_export")):
        source = root / f"{label}.cpp"
        source.write_text('#include <cstdio>\nextern "C" int ' + symbol + '(void*) {'
            'FILE* f=fopen(' + json.dumps(str(root / "marker")) + ',"w");'
            'if(f){fputs("' + label + '",f);fclose(f);}return 0;}')
        subprocess.run(["c++", "-shared", "-fPIC", str(source), "-o", str(root / f"{label}.dll")], check=True)
    shutil.copyfile(root / "first.dll", mod / "native/sample.dll")
    execute("native.lua", root, SCRIPTS, root / "second.dll", root / "bad.dll")


def companion_fixture(root, payload):
    mod = root / "mtmod/mods/rafal.production-export"
    shutil.copytree(payload, mod)
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": "rafal.production-export", "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/production.dll"},
    }))
    settings(root, "rafal.production-export")
    for name in ("production-export", "fleet-checkpoints"):
        (root / "state" / name).mkdir(parents=True)
    execute("companion.lua", root, SCRIPTS)


def startup_fixture(root, hot_reload):
    name = "fixture.startup"
    mod = root / "mtmod/mods" / name
    (mod / "Scripts").mkdir(parents=True)
    (mod / "native").mkdir()
    settings(root, name)
    # This file models the installer's transaction-owned directory creation.
    (root / "mtmod/control/.keep").write_text("")
    (root / "mtmod/runtime-index.json").write_text(json.dumps({"version": 1, "mods": [name]}))
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
        "native_reload": {"contract": "stateless-sampler-v1", "symbol": "fixture_sample"},
    }))
    (mod / "native/sample.dll").write_text("harmless fixture bytes")
    (mod / "Scripts/main.lua").write_text('''local sample=assert(package.loadlib(
    mtmod_context.mod_root.."/native/sample.dll","fixture_sample"))
LoopInGameThreadWithDelay(10,sample)
''')
    installed = root / "MotorTown/Binaries/Win64/ue4ss/Mods/MTModHost/Scripts"
    installed.mkdir(parents=True)
    for name in ("host.lua", "json.lua", "dev.lua", "native-reload.lua"):
        if not hot_reload and name in ("dev.lua", "native-reload.lua"):
            continue
        shutil.copyfile(SCRIPTS / name, installed / name)
    mode = "hot-reload" if hot_reload else "static"
    shutil.copyfile(SCRIPTS.parent / "entrypoints" / f"{mode}.lua", installed / "main.lua")
    execute("startup.lua", installed / "main.lua", mode)


def loader_fixture(root):
    name = "fixture.loaders"
    mod = root / "mtmod/mods" / name
    (mod / "Scripts").mkdir(parents=True)
    settings(root, name)
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua"},
    }))
    (mod / "Scripts/main.lua").write_text("")
    (mod / "Scripts/value.lua").write_text('answer = 42\nreturn "first", "second"\n')
    (mod / "Scripts/named.lua").write_text("local name, path = ...\nreturn { name = name, path = path }\n")
    execute("loaders.lua", root, SCRIPTS)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--companion-dist", type=Path)
    args = parser.parse_args()
    for hot_reload in (False, True):
        with tempfile.TemporaryDirectory() as work:
            startup_fixture(Path(work), hot_reload)
    with tempfile.TemporaryDirectory() as work:
        loader_fixture(Path(work))
    # native_fixture builds its libraries with GCC/Clang flags. A missing
    # compiler elsewhere stays a failure.
    if sys.platform == "win32":
        print("SKIPPED native.lua: the fixture libraries need a Unix C++ compiler")
    else:
        with tempfile.TemporaryDirectory() as work:
            native_fixture(Path(work))
    if args.companion_dist:
        with tempfile.TemporaryDirectory() as work:
            companion_fixture(Path(work), args.companion_dist)
    else:
        print("SKIPPED companion.lua: no --companion-dist payload given")
