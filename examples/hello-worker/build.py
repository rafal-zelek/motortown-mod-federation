# /// script
# requires-python = ">=3.11"
# dependencies = ["ziglang==0.17.1"]
# ///
"""Builds mod/native/worker.dll for Windows x64, on any OS: uv run build.py"""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parent
with tempfile.TemporaryDirectory() as work:
    # Built aside: only the DLL belongs in the mod, not the linker's other files.
    dll = Path(work) / "worker.dll"
    subprocess.run([
        sys.executable, "-m", "ziglang", "c++", "-target", "x86_64-windows-gnu",
        "-shared", "-std=c++17", "-O2", "-s", "-Wall", "-Wextra",
        "-static",
        str(root / "src/worker.cpp"), "-o", str(dll),
    ], check=True)
    (root / "mod/native").mkdir(exist_ok=True)
    shutil.copyfile(dll, root / "mod/native/worker.dll")
print("built mod/native/worker.dll")
