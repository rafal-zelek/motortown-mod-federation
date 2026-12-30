# /// script
# requires-python = ">=3.11"
# dependencies = ["ziglang==0.17.1"]
# ///
"""Builds mod/native/hello.dll for Windows x64, on any OS: uv run build.py"""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as work:
    # Built aside: only the DLL belongs in the mod, not the linker's other files.
    dll = Path(work) / "hello.dll"
    subprocess.run([
        sys.executable, "-m", "ziglang", "c++", "-target", "x86_64-windows-gnu",
        "-shared", "-std=c++17", "-O2", "-s", "-Wall", "-Wextra",
        "-fno-exceptions", "-fno-rtti", "-nostdlib++",
        str(root / "src/hello.cpp"), "-o", str(dll),
    ], check=True)
    (root / "mod/native").mkdir(exist_ok=True)
    shutil.copyfile(dll, root / "mod/native/hello.dll")
print("built mod/native/hello.dll")
