#!/bin/sh
# Builds version.dll, or the file named by $1. The same compiler gives the same
# bytes. The committed DLL comes from the pinned toolchain named in README.md;
# another mingw gives a working DLL with other bytes.
set -eu
out=${1:-$(dirname "$0")/version.dll}
case $out in /*) ;; *) out=$PWD/$out ;; esac
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cc=${CC:-x86_64-w64-mingw32-gcc}
"$cc" -c -Os -Wall -Wextra -Werror -ffreestanding -fno-ident \
    -fno-stack-protector -fasynchronous-unwind-tables -o "$work/proxy.o" proxy.c
# The linker may record the object's name, so it is always the same.
(cd "$work" && "$cc" -shared -nostdlib -s -o version.dll proxy.o "$OLDPWD/proxy.def" -lkernel32 \
    -Wl,--entry,DllMain -Wl,--subsystem,windows -Wl,--no-insert-timestamp -Wl,--disable-auto-image-base)
mv "$work/version.dll" "$out"
