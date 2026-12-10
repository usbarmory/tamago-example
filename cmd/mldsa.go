// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

package cmd

import (
	"crypto/mldsa"
	"regexp"

	"github.com/usbarmory/tamago-example/shell"
)

func init() {
	shell.Add(shell.Cmd{
		Name:    "pqdsa",
		Args:    2,
		Pattern: regexp.MustCompile(`^pqdsa (\d+) (\d+)`),
		Syntax:  "<size> <sec>",
		Help:    "benchmark post-quantum ML-DSA",
		Fn:      dsaCmd,
	})
}

func dsaCmd(_ *shell.Interface, arg []string) (res string, err error) {
	sk, _ := mldsa.GenerateKey(mldsa.MLDSA87())

	fn := func(buf []byte) (_ string, err error) {
		_, err = sk.Sign(nil, buf, nil)
		return
	}

	return cipherCmd(arg, "ml-dsa-87", fn)
}
