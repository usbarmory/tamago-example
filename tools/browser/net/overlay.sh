#!/bin/sh
#
# Copyright (c) The TamaGo Authors. All Rights Reserved.
#
# Use of this source code is governed by the license
# that can be found in the LICENSE file.
#
# Generates a Go build overlay adding a socket hook (net.SocketFunc) to the
# GOOS=js net package of the Go distribution in use, see net_hook_js.go.
#
# usage: overlay.sh <GOROOT> <output directory>

set -e

GOROOT="$1"
OUT="$2"
DIR=$(cd "$(dirname "$0")" && pwd)
SRC="$GOROOT/src/net/net_fake.go"

if [ ! -f "$SRC" ]; then
	echo "overlay.sh: $SRC not found" >&2
	exit 1
fi

mkdir -p "$OUT"

# invoke the hook at the beginning of socket()
awk '
	/^func socket\(ctx context.Context, net string, family, sotype, proto int, / && !done {
		print
		print "\tif fd, ok, err := hookSocket(ctx, net, family, sotype, laddr, raddr); ok {"
		print "\t\treturn fd, err"
		print "\t}"
		print ""
		done = 1
		next
	}
	{ print }
	END { if (!done) exit 1 }
' "$SRC" > "$OUT/net_fake.go" || {
	echo "overlay.sh: unsupported $SRC, socket() not found" >&2
	exit 1
}

cp -f "$DIR/net_hook_js.go" "$OUT/net_hook_js.go"

cat > "$OUT/overlay.json" <<EOF
{
	"Replace": {
		"$GOROOT/src/net/net_fake.go": "$OUT/net_fake.go",
		"$GOROOT/src/net/net_hook_js.go": "$OUT/net_hook_js.go"
	}
}
EOF
