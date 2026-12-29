#!/bin/sh
# Runs the committed proxy on Windows (Git Bash, with a 64-bit MinGW gcc).
set -eux
here=$(cd "$(dirname "$0")" && pwd)
game=$(mktemp -d)
cc=${CC:-gcc}
mkdir "$game/ue4ss"
"$cc" -Wall -Werror -o "$game/host.exe" "$here/host.c" -lversion
"$cc" -Wall -Werror -shared -o "$game/ue4ss/UE4SS.dll" "$here/ue4ss.c"
cp "$here/../version.dll" "$game/"
cd "$game"

./host.exe
test -e ue4ss-loaded
test ! -e mtmod-loader.log

# Without UE4SS the game still runs, and the log says why.
rm ue4ss-loaded ue4ss/UE4SS.dll
./host.exe
test ! -e ue4ss-loaded
grep -F 'cannot load ue4ss\UE4SS.dll (GetLastError 126)' mtmod-loader.log
