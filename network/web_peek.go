// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

package network

import (
	"github.com/usbarmory/peek"
)

func init() {
	// register explorer at http(s)://<target>/regs/
	peek.Mount(nil, "/regs/")
}
