"""Lua 5.4 host fixtures; optionally smoke-test an actual built mod payload."""
import argparse
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import tomllib

from lupa.lua54 import LuaRuntime

SCRIPTS = Path(__file__).resolve().parents[1] / "lua"
TESTS = Path(__file__).resolve().parent
REPOSITORY = TESTS.parents[1]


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


def mod_fixture(root, payload, recipe_file, every_feature):
    """Smoke test of any built mod payload, described only by its release recipe."""
    recipe = tomllib.loads(recipe_file.read_text())
    name = recipe["mod"]["id"]
    mod = root / "mtmod/mods" / name
    shutil.copytree(payload, mod)
    descriptor = {
        "id": name, "target": "dedicated", "version": recipe["mod"]["version"],
        "entrypoints": recipe["entrypoints"],
    }
    if "native_reload" in recipe:
        descriptor["native_reload"] = recipe["native_reload"]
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
    (root / "mtmod/runtime-index.json").write_text(json.dumps({"version": 1, "mods": [name]}))
    execute("mod.lua", root.as_posix(), SCRIPTS, name)


def documented_examples(page):
    """Each Lua block of the page with its section, extra files and shown log."""
    title, files, examples = "", {}, []
    blocks = re.finditer(r"^#+ ([^\n]+)$|^```(\w*)\n(.*?)^```$", page, re.M | re.S)
    pending = None
    for heading, language, body in (match.groups() for match in blocks):
        if heading:
            assert not pending and not files, f"{title}: a Lua example without its log"
            title = heading
        elif language == "lua":
            assert not pending, f"{title}: a Lua example without its log"
            name = re.match(r"-- (Scripts/\w+\.lua)\n", body)
            files[name[1] if name else "Scripts/main.lua"] = body
            pending = "Scripts/main.lua" in files
        elif pending:
            assert language == "text", f"{title}: a Lua example without its log"
            examples.append((title, files, body.rstrip("\n")))
            pending, files = None, {}
    assert not pending and not files, f"{title}: a Lua example without its log"
    return examples


def docs_fixture():
    """Runs every example of docs/lua-api.md with the example mod's settings."""
    page = (REPOSITORY / "docs/lua-api.md").read_text()
    recipe = tomllib.loads((REPOSITORY / "examples/hello-mod/creator-release.toml").read_text())
    name = recipe["mod"]["id"]
    refused = re.findall(r"^\| `(\w+)` \|", page.split("## Functions you cannot use")[1].split("\n## ")[0], re.M)
    assert refused, "no refused functions listed"
    examples = documented_examples(page)
    assert examples, "no Lua examples found"
    for title, files, log in examples:
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            mod = root / "mtmod/mods" / name
            for folder in (mod / "Scripts", mod / "native", root / "mtmod/data" / name,
                           root / "mtmod/config", root / "mtmod/control"):
                folder.mkdir(parents=True)
            for path, text in files.items():
                (mod / path).write_text(text)
            (mod / "greeting.txt").write_text("Good evening\n")
            (mod / "native/sample.dll").write_text("harmless fixture bytes")
            (root / "DedicatedServerConfig.json").write_text("{}")
            (mod / "mtmod-runtime.json").write_text(json.dumps({
                "id": name, "target": "dedicated", "version": "0.1.0",
                "entrypoints": {"lua": "Scripts/main.lua", "native": "native/sample.dll"},
            }))
            (root / f"mtmod/config/{name}.json").write_text(json.dumps({
                "features": {key: field["default"] for key, field in recipe["features"].items()},
                "config": recipe_settings(recipe["config"]),
            }))
            (root / "mtmod/runtime-index.json").write_text(json.dumps({"version": 1, "mods": [name]}))
            starts = "is inactive" not in log
            execute("docs_examples.lua", root.as_posix(), SCRIPTS, name, title, log,
                    " ".join(refused) if starts else "")
    print(f"Documented examples: {len(examples)} of docs/lua-api.md print the log they show")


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
    docs_fixture()
    # native_fixture builds its libraries with GCC/Clang flags. A missing
    # compiler elsewhere stays a failure.
    if sys.platform == "win32":
        print("SKIPPED native.lua: the fixture libraries need a Unix C++ compiler")
    else:
        with tempfile.TemporaryDirectory() as work:
            native_fixture(Path(work))
    with tempfile.TemporaryDirectory() as work:
        reload_fixture(Path(work))
    if args.mod_dist:
        for every_feature in (False, True):
            with tempfile.TemporaryDirectory() as work:
                mod_fixture(Path(work), args.mod_dist, args.mod_recipe, every_feature)
    else:
        print("SKIPPED mod.lua: no --mod-dist payload given")
