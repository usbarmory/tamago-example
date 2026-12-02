// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build wasm

package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"syscall/js"
	"time"

	"github.com/usbarmory/tamago-example/shell"
)

// The wasm target runs hardware independent code under GOOS=js GOARCH=wasm
// within a browser tab, the console is the page terminal which is attached to
// standard input/output by the JavaScript loader (see tools/browser).
const boardName = "js/wasm"

// memory limit for memTest, the wasm32 address space is 4 GiB
const RamSize = 1 << 30

var NIC interface{}

var start = time.Now()

func init() {
	Terminal = struct {
		io.Reader
		io.Writer
	}{os.Stdin, os.Stdout}
}

func date(epoch int64) {
	// the browser clock cannot be changed
	log.Printf("unsupported")
}

func uptime() (ns int64) {
	return int64(time.Since(start))
}

func memRegion() (start uint64, end uint64) {
	return 0, RamSize
}

func userAgent() string {
	if nav := js.Global().Get("navigator"); nav.Truthy() {
		return nav.Get("userAgent").String()
	}

	return "unknown"
}

func infoCmd(_ *shell.Interface, _ []string) (string, error) {
	var res bytes.Buffer
	var m runtime.MemStats

	runtime.ReadMemStats(&m)

	fmt.Fprintf(&res, "Runtime ......: %s %s/%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&res, "Heap .........: %d MiB in use, %d MiB from host\n", m.HeapAlloc/(1024*1024), m.Sys/(1024*1024))
	fmt.Fprintf(&res, "Board ........: %s\n", boardName)
	fmt.Fprintf(&res, "User agent ...: %s\n", userAgent())

	return res.String(), nil
}

func rebootCmd(_ *shell.Interface, _ []string) (_ string, err error) {
	return "", errors.New("unsupported, reload the page")
}

func cryptoTest() {
	spawn(btcTest)
	spawn(kemTest)
}

func storageTest() {
	return
}

func wakeTest() (tag string, res string) {
	return "unsupported", ""
}

func HasNetwork() (_ bool, eth bool) {
	return false, os.Getenv("NET_RELAY") != ""
}

func Target() (name string, freq uint32) {
	return "wasm", 0
}
