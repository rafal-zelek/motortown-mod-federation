#!/bin/sh
# Builds mtmod.dll, or the file named by $1. The committed DLL comes from the toolchain
# named in ../proxy/README.md; another MinGW-w64 gives a working DLL with other bytes.
set -eu
out=${1:-$(dirname "$0")/mtmod.dll}
case $out in /*) ;; *) out=$PWD/$out ;; esac
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cc=${CC:-x86_64-w64-mingw32-gcc}
"$cc" -c -Os -Wall -Wextra -Werror -fno-ident -o "$work/mtmod.o" mtmod.c
# The linker may record the object's name, so it is always the same.
(cd "$work" && "$cc" -shared -s -o mtmod.dll mtmod.o \
    -Wl,--no-insert-timestamp -Wl,--disable-auto-image-base)
mv "$work/mtmod.dll" "$out"
