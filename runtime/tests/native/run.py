"""Tests the contract of native/mtmod.h with real libraries, in C++ and in Rust.

Linux and macOS: the libraries are built for this system and run in lupa's Lua, with
windows.h here standing in for UE4SS.dll. Needs a C++ compiler, Cargo and lupa.

Windows: --ue4ss UE4SS.dll runs the committed mtmod.dll and the Windows builds of the
libraries in the Lua of that UE4SS.dll. Needs Cargo and the ziglang package.
"""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
REPO = HERE.parents[2]
WINDOWS = sys.platform == "win32"


def compile_library(source, library, *flags):
    if WINDOWS:
        command = [sys.executable, "-m", "ziglang", "c++", "-target", "x86_64-windows-gnu", "-static", "-O2", "-s"]
    elif source.suffix == ".c":
        command = ["cc", "-fPIC"]
    else:
        command = ["c++", "-fPIC", "-std=c++17", "-pthread"]
    command += ["-shared", "-Wall", "-Wextra", "-I", str(REPO / "native"), *flags]
    subprocess.run([*command, str(source), "-o", str(library)], check=True)
    return library


def cargo(folder, *arguments):
    """Builds a cdylib and returns its path, as Cargo reports it."""
    output = subprocess.run(
        ["cargo", "build", "--release", "--message-format=json-render-diagnostics", *arguments],
        cwd=folder, check=True, stdout=subprocess.PIPE, text=True,
    ).stdout
    last = [message for message in map(json.loads, output.splitlines()) if message["reason"] == "compiler-artifact"][-1]
    return Path(next(name for name in last["filenames"] if name.endswith((".dll", ".so", ".dylib"))))


def install(root, name, scripts, library, config):
    mod = root / "mtmod/mods" / name
    shutil.copytree(scripts, mod / "Scripts")
    (mod / "native").mkdir()
    shutil.copyfile(library, mod / "native/mod.dll")
    (mod / "mtmod-runtime.json").write_text(json.dumps({
        "id": name, "target": "dedicated", "version": "1.0.0",
        "entrypoints": {"lua": "Scripts/main.lua", "native": "native/mod.dll"},
    }))
    (root / f"mtmod/config/{name}.json").write_text(json.dumps({"features": {}, "config": config}))
    (root / "mtmod/data" / name).mkdir(parents=True)


def lua(value):
    """A Lua literal. JSON's strings are Lua strings as long as they are plain ASCII."""
    if isinstance(value, dict):
        return "{" + ",".join(f"[{lua(key)}]={lua(item)}" for key, item in value.items()) + "}"
    if isinstance(value, list):
        return "{" + ",".join(map(lua, value)) + "}"
    return json.dumps(value.as_posix() if isinstance(value, Path) else value)


def run(work, language, ue4ss, shared):
    root = work / language["example"]
    (root / "mtmod/config").mkdir(parents=True)
    (root / "mtmod/control").mkdir()
    example = REPO / "examples" / language["example"]
    install(root, "you." + language["example"], example / "mod/Scripts", language["library"], {"interval_seconds": 1})
    scripts = root / "probe"
    scripts.mkdir()
    (scripts / "main.lua").write_text("""for _, name in ipairs({ "echo", "apply", "nine", "nothing", "refuse", "raise", "folders", "shutdown_attempts" }) do
    _G[name] = assert(package.loadlib(mtmod_context.native_path, name))
end
""")
    install(root, "fixture.probe", scripts, language["probe"], {})
    arguments = dict(shared, root=root, scripts=REPO / "runtime/lua", example=language["example"])
    script = f"arg = {lua(arguments)}\nassert(loadfile({lua(HERE / 'test.lua')}))()\n"
    if not WINDOWS:
        from lupa.lua54 import LuaRuntime
        LuaRuntime().execute(script)
        return
    # finish() ends the process, with UE4SS still in it.
    script = f"""local ok, problem = xpcall(function() {script} end, debug.traceback)
if not ok then io.stderr:write(problem, "\\n") end
io.stdout:flush()
package.loadlib({lua(shared["tools"])}, "finish")(ok and 0 or 1)
"""
    file = root / "test.lua"
    file.write_text(script)
    subprocess.run([str(work / "ue4ss.exe"), str(ue4ss), str(file)], check=True, timeout=120)


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--ue4ss", type=Path, help="the real UE4SS.dll, on Windows")
    ue4ss = parser.parse_args().ue4ss
    if bool(ue4ss) != WINDOWS:
        parser.error("--ue4ss is for Windows, and needed there")
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as folder:
        work = Path(folder).resolve()
        broken = {}
        if WINDOWS:
            ue4ss = ue4ss.resolve()
            bridge = REPO / "runtime/native/mtmod.dll"
            subprocess.run([sys.executable, "-m", "ziglang", "cc", "-target", "x86_64-windows-gnu",
                            str(HERE / "ue4ss.c"), "-o", str(work / "ue4ss.exe")], check=True)
        else:
            from lupa import lua54
            flags = [f"-DLUA_LIBRARY={json.dumps(lua54.__file__)}", "-I", str(HERE)]
            source = REPO / "runtime/native/mtmod.c"
            bridge = compile_library(source, work / "mtmod.dll", *flags)
            broken[compile_library(source, work / "names.dll", *flags, "-DBROKEN_NAMES")] = [
                "does not support this UE4SS (of an unknown version)", "?set_number@", "?is_bool@"]
            broken[compile_library(source, work / "layout.dll", *flags, "-DBROKEN_LAYOUT")] = ["has another layout"]
        shared = {"bridge": bridge, "tools": compile_library(HERE / "tools.cpp", work / "tools.dll"), "broken": broken}
        for language in (
            {"example": "hello-worker",
             "library": compile_library(REPO / "examples/hello-worker/src/worker.cpp", work / "worker.dll"),
             "probe": compile_library(HERE / "probe.cpp", work / "probe.dll")},
            {"example": "hello-rust-sqlite",
             "library": cargo(REPO / "examples/hello-rust-sqlite"),
             "probe": cargo(REPO / "native/rust", "--example", "probe")},
        ):
            run(work, language, ue4ss, shared)


if __name__ == "__main__":
    main()
