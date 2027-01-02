# Hello Rust SQLite

A DLL in Rust that counts its calls in a SQLite database. Every minute `UE4SS.log` gets
`[hello-rust-sqlite] call 7`, and the count goes on after a hot reload or a restart. New to
DLLs? Start with [Hello Native](../hello-native/README.md), in C++.

```text
hello-rust-sqlite/
├── creator-release.toml    name, version, settings and the DLL's path
├── Cargo.toml              the crates: mtmod for Lua, rusqlite with SQLite built in
├── src/lib.rs              the count, the thread that saves it, and the shutdown
└── mod/Scripts/main.lua    calls the DLL and logs the count
```

`Cargo.toml` takes the `mtmod` crate from this repository. In your own one, use the line
with `git` in there instead.

Build it with Rust and a C compiler, which SQLite needs. On Windows, with the Visual Studio
build tools, in Git Bash:

```sh
cargo build --release
mkdir -p mod/native
cp target/release/hello_rust_sqlite.dll mod/native/
```

On macOS or Linux, with MinGW-w64:

```sh
rustup target add x86_64-pc-windows-gnu
cargo build --release --target x86_64-pc-windows-gnu
mkdir -p mod/native
cp target/x86_64-pc-windows-gnu/release/hello_rust_sqlite.dll mod/native/
```

The DLL has about 3 MB and needs no other files. Then, in a game or server folder that has
[hot reload](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/hot-reload.md)
on:

```sh
mtpm add --dev ../hello-rust-sqlite   # once, then start the game or server
mtmod reload you.hello-rust-sqlite    # after every edit, for Rust after the build and cp
```

The database is `mtmod/data/you.hello-rust-sqlite/counter.db`. Only the worker thread
writes to it, so the game never waits for the disk. `mtmod::shutdown!` ends the thread,
which saves the last count and closes the database, and the next copy of the DLL opens it
again.

The contract behind the crate, for other languages too:
[Native mods](https://github.com/rafal-zelek/motortown-mod-federation/blob/main/docs/native-mods.md).

Not run in the game or under Wine. CI runs the same source on Windows in the Lua of the real
`UE4SS.dll`.
