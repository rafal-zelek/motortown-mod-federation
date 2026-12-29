#!/bin/sh
# Run from any directory; all generated files and the one-use key stay temporary.
set -eu
example_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
repo_dir=$(CDPATH= cd -- "$example_dir/../.." && pwd)
demo_dir=$(mktemp -d "${TMPDIR:-/tmp}/mtmod-inert.XXXXXXXX")
trap 'rm -rf "$demo_dir"' EXIT HUP INT TERM
cd "$repo_dir"
go build -o "$demo_dir/mtmod" ./cmd/mtmod
go run ./examples/inert-mod/prepare.go "$example_dir" "$demo_dir"
cd "$demo_dir"
"$demo_dir/mtmod" bundle ./dist --file creator-release.toml --key-file signing.seed
"$demo_dir/mtmod" release verify --directory release --keyring trusted-keyring.json
