// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build tamago

package network

import (
	"net"
)

func setDefaultNS(servers []string) {
	net.SetDefaultNS(servers)
}
