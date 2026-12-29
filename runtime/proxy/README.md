# version.dll proxy

Starts UE4SS in the Motor Town dedicated server. The server's program imports
`VERSION.dll` and never loads the official UE4SS proxy, `dwmapi.dll`.

`version.dll` loads the system `version.dll` by its full path, passes all 17
exports on to it, and loads `ue4ss\UE4SS.dll` from its own folder. If a DLL cannot
be loaded, the game goes on, and `mtmod-loader.log` beside the proxy gets a line:

```text
cannot load ue4ss\UE4SS.dll (GetLastError 126)
```

The next start removes that log. A function that the system DLL lacks returns `0`.
Wine has no `GetFileVersionInfoByHandle`; the server does not use it.

Under Wine, `WINEDLLOVERRIDES` must include `version=n,b`.

## Origin and licence

Written for this repository, under its [MIT licence](../../LICENSE). It contains no
code from UE4SS or other proxies. The export names and numbers are those of the
Windows system DLL.

## Build

`mtpm` embeds the committed `version.dll`. It is built by llvm-mingw 20261215
(clang 23.1.8), and CI checks that the source still gives the same bytes. To
build it again, unpack
[that release](https://github.com/mstorsjo/llvm-mingw/releases/tag/20261215) and run:

```sh
CC=/path/to/llvm-mingw/bin/x86_64-w64-mingw32-gcc runtime/proxy/build.sh
```

Any other MinGW-w64 gives a working DLL with other bytes. `test/run.sh` runs the
committed DLL on Windows.
