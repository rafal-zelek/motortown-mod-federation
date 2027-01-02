"""Lua 5.4 host fixtures; optionally smoke-test an actual built mod payload."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import tomllib

from lupa import lua54
from lupa.lua54 import LuaRuntime

SCRIPTS = Path(__file__).resolve().parents[1] / "lua"
TESTS = Path(__file__).resolve().parent


def execute(name, *arguments):
    runtime = LuaRuntime()
    runtime.globals().arg = runtime.table_from([value if callable(value) else str(value) for value in arguments])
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


def beside_fixture(root):
    name = "fixture.beside"
    mod = root / "mtmod/mods" / name
    (mod / "Scripts").mkdir(parents=True)
    (mod / "native/sample.mtmod-2.dll/in-use").mkdir(parents=True)
    settings(root, name)
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
    }))
    (mod / "Scripts/main.lua").write_text("""local look = assert(package.loadlib(mtmod_context.native_path, "look"))
LoopInGameThreadWithDelay(10, look)
""")
    source = root / "beside.cpp"
    source.write_text("""#include <dlfcn.h>
#include <fstream>
#include <string>
extern "C" int look(void*) {
    Dl_info self;
    dladdr(reinterpret_cast<void*>(&look), &self);
    std::string folder(self.dli_fname);
    folder.resize(folder.rfind('/') + 1);
    std::ofstream(SEEN) << std::ifstream(folder + "patterns.txt").rdbuf();
    return 0;
}
""")
    # Built elsewhere: macOS takes the built path as the name of the library.
    subprocess.run(["c++", "-std=c++17", "-shared", "-fPIC", f"-DSEEN={json.dumps(str(root / 'seen'))}",
                    str(source), "-o", str(root / "beside.dll"), "-ldl"], check=True)
    shutil.copyfile(root / "beside.dll", mod / "native/sample.dll")
    execute("beside.lua", root.as_posix(), SCRIPTS)


def threads():
    """How many threads this process has."""
    if sys.platform == "linux":
        return len(os.listdir("/proc/self/task"))
    listing = subprocess.run(["ps", "-M", "-p", str(os.getpid())], check=True, capture_output=True, text=True)
    return len(listing.stdout.splitlines()) - 1


def shutdown_fixture(root):
    """examples/hello-worker with its real DLL source, built for this machine."""
    example = TESTS.parents[1] / "examples/hello-worker"
    name = "you.hello-worker"
    mod = root / "mtmod/mods" / name
    shutil.copytree(example / "mod", mod, ignore=shutil.ignore_patterns("native"))
    (mod / "native").mkdir()
    settings(root, name)
    (root / f"mtmod/config/{name}.json").write_text('{"features":{},"config":{"interval_seconds":1}}')
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/worker.dll"},
    }))
    for source, library in (
        (example / "src/worker.cpp", root / "worker.dll"),
        (TESTS / "native/stubborn.cpp", root / "stubborn.dll"),
    ):
        subprocess.run([
            "c++", "-std=c++17", "-shared", "-fPIC", "-pthread", "-Wall", "-Wextra",
            f"-DLUA_LIBRARY={json.dumps(lua54.__file__)}",
            "-I", str(TESTS / "native"), "-I", str(TESTS.parents[1] / "native"),
            str(source), "-o", str(library), "-ldl",
        ], check=True)
    # Copied: macOS takes a library built at a path for the one it loads from there.
    shutil.copyfile(root / "worker.dll", mod / "native/worker.dll")
    execute("shutdown.lua", root, SCRIPTS, root / "stubborn.dll", threads, time.sleep)


def reload_fixture(root):
    name = "fixture.reload"
    mod = root / "mtmod/mods" / name
    (mod / "Scripts").mkdir(parents=True)
    (mod / "native").mkdir()
    settings(root, name)
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
    }))
    (mod / "native/sample.dll").write_text("harmless fixture bytes")
    (mod / "Scripts/state.lua").write_text("return {}\n")
    (mod / "Scripts/main.lua").write_text("""state = require("state")
local sample = assert(package.loadlib(mtmod_context.mod_root .. "/native/sample.dll", "fixture_sample"))
RegisterHook("/Script/Fixture:Call", function() end)
LoopInGameThreadWithDelay(10, sample)
LoopInGameThreadWithDelay(20, function() end)
""")
    execute("reload.lua", root.as_posix(), SCRIPTS)


def recipe_settings(fields):
    """Defaults of a recipe's [config] tables; a table with a type is one setting."""
    return {
        name: field["default"] if isinstance(field.get("type"), str) else recipe_settings(field)
        for name, field in fields.items()
    }


def mod_fixtures(root, payload, recipe_file, every_feature):
    """Smoke test of each mod of a release recipe. A [[mods]] recipe has one
    folder per mod in the build."""
    recipe = tomllib.loads(recipe_file.read_text())
    if "mod" in recipe:
        mod_fixture(root, payload, recipe, every_feature)
        return
    for mod in recipe["mods"]:
        one = dict(mod, mod=dict(mod, version=recipe["version"]))
        mod_fixture(root / mod["id"], payload / mod["id"], one, every_feature)


def mod_fixture(root, payload, recipe, every_feature):
    """Smoke test of any built mod payload, described only by its release recipe."""
    name = recipe["mod"]["id"]
    mod = root / "mtmod/mods" / name
    shutil.copytree(payload, mod)
    descriptor = {
        "id": name, "target": recipe["mod"].get("target", "dedicated"), "version": recipe["mod"]["version"],
        "entrypoints": recipe["entrypoints"],
    }
    (mod / "mtmod-runtime.json").write_text(json.dumps(descriptor))
    (root / "mtmod/control").mkdir(parents=True)
    (root / "mtmod/config").mkdir()
    (root / "mtmod/data" / name).mkdir(parents=True)
    (root / f"mtmod/config/{name}.json").write_text(json.dumps({
        "features": {
            key: every_feature or field["default"] for key, field in recipe.get("features", {}).items()
        },
        "config": recipe_settings(recipe.get("config", {})),
    }))
    target = descriptor["target"] if isinstance(descriptor["target"], str) else descriptor["target"][0]
    (root / "mtmod/runtime-index.json").write_text(json.dumps({"version": 1, "target": target, "mods": [name]}))
    execute("mod.lua", root.as_posix(), SCRIPTS, name)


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


def isolation_fixture(root):
    healthy = """RegisterHook("/Script/Fixture:Call", function() end)
LoopInGameThreadWithDelay(10, function() end)
"""
    mods = {
        "good.first": healthy,
        "bad.load": """leaked = true
RegisterHook("/Script/Fixture:Call", function() end)
assert(io.open(mtmod_context.data_root .. "/absent/file", "rb"), "cannot open fixture data")
""",
        "bad.native": 'assert(package.loadlib(mtmod_context.mod_root .. "/other.dll", "x"))',
        # The hook and the first timer are live before the second timer fails.
        "bad.start": healthy + "LoopInGameThreadWithDelay(13, function() end)\n",
        "dependent.direct": healthy,
        "dependent.indirect": healthy,
        "bad.hook": 'RegisterHook("/Script/Fixture:Refused", function() end)',
        "good.optional": """local ok, why = pcall(RegisterHook, "/Script/Fixture:Refused", function() end)
assert(not ok)
refusal = why
""" + healthy,
        "good.dependent": healthy,
        "good.last": healthy,
    }
    (root / "mtmod/control").mkdir(parents=True)
    (root / "mtmod/config").mkdir()
    for name, source in mods.items():
        mod = root / "mtmod/mods" / name
        (mod / "Scripts").mkdir(parents=True)
        (mod / "mtmod-runtime.json").write_text(json.dumps({
            "id": name, "target": "dedicated", "version": "1.0.0",
            "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
        }))
        (mod / "Scripts/main.lua").write_text(source)
        (root / f"mtmod/config/{name}.json").write_text('{"features":{},"config":{}}')
    (root / "mtmod/data/good.first").mkdir(parents=True)
    (root / "mtmod/runtime-index.json").write_text(json.dumps({
        "version": 1, "mods": list(mods), "dependencies": {
            "dependent.direct": ["bad.load"],
            "dependent.indirect": ["dependent.direct"],
            "good.dependent": ["good.first"],
        },
    }))
    execute("isolation.lua", root.as_posix(), SCRIPTS)


def target_fixture(root):
    """Mods for the client, the server and both, some with a DLL."""
    mods = {
        "for.client": ("client", "native/client.dll"),
        "for.both": (["dedicated", "client"], None),
        "for.dedicated": ("dedicated", None),
        "for.unstated": (None, None),
        # Loads a DLL that it ships but does not declare.
        "undeclared.dll": (["client", "dedicated"], None),
    }
    (root / "mtmod/config").mkdir(parents=True)
    for name, (target, native) in mods.items():
        mod = root / "mtmod/mods" / name
        (mod / "Scripts").mkdir(parents=True)
        (mod / "native").mkdir()
        (mod / "native/client.dll").write_text("harmless fixture bytes")
        descriptor = {"id": name, "version": "1.0.0", "entrypoints": {"lua": "Scripts/main.lua"}}
        if target:
            descriptor["target"] = target
        if native:
            descriptor["entrypoints"]["native"] = native
        (mod / "mtmod-runtime.json").write_text(json.dumps(descriptor))
        (mod / "Scripts/part.lua").write_text("return mtmod_context.target\n")
        source = 'assert(require("part") == mtmod_context.target)\n'
        if native:
            source += 'LoopInGameThreadWithDelay(10, assert(package.loadlib(mtmod_context.native_path, "sample")))\n'
        if name == "undeclared.dll":
            source += 'assert(package.loadlib(mtmod_context.mod_root .. "/native/client.dll", "sample"))\n'
        (mod / "Scripts/main.lua").write_text(source)
        (root / f"mtmod/config/{name}.json").write_text('{"features":{},"config":{}}')
    execute("target.lua", root.as_posix(), SCRIPTS, *mods)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mod-dist", "--companion-dist", type=Path, help="built mod payload directory")
    parser.add_argument("--mod-recipe", type=Path, help="the payload's release recipe (TOML)")
    args = parser.parse_args()
    if bool(args.mod_dist) != bool(args.mod_recipe):
        parser.error("--mod-dist and --mod-recipe go together")
    for hot_reload in (False, True):
        with tempfile.TemporaryDirectory() as work:
            startup_fixture(Path(work), hot_reload)
    with tempfile.TemporaryDirectory() as work:
        loader_fixture(Path(work))
    with tempfile.TemporaryDirectory() as work:
        isolation_fixture(Path(work))
    with tempfile.TemporaryDirectory() as work:
        target_fixture(Path(work))
    # native_fixture builds its libraries with GCC/Clang flags. A missing
    # compiler elsewhere stays a failure.
    if sys.platform == "win32":
        print("SKIPPED native.lua and shutdown.lua: the fixture libraries need a Unix C++ compiler")
    else:
        with tempfile.TemporaryDirectory() as work:
            native_fixture(Path(work))
        with tempfile.TemporaryDirectory() as work:
            shutdown_fixture(Path(work))
        with tempfile.TemporaryDirectory() as work:
            beside_fixture(Path(work).resolve())
    with tempfile.TemporaryDirectory() as work:
        reload_fixture(Path(work))
    if args.mod_dist:
        for every_feature in (False, True):
            with tempfile.TemporaryDirectory() as work:
                mod_fixtures(Path(work), args.mod_dist, args.mod_recipe, every_feature)
    else:
        print("SKIPPED mod.lua: no --mod-dist payload given")
