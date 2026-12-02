// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build tamago

package cmd

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"runtime"
	"runtime/goos"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/usbarmory/tamago-example/shell"
	"github.com/usbarmory/tamago/dma"
)

var (
	once sync.Once
	idle func(pollUntil int64)
)

func init() {
	shell.Add(shell.Cmd{
		Name: "halt",
		Help: "halt the machine",
		Fn:   haltCmd,
	})

	shell.Add(shell.Cmd{
		Name:    "cpuidle",
		Args:    1,
		Pattern: regexp.MustCompile(`^cpuidle (on|off)$`),
		Help:    "CPU idle time management control",
		Syntax:  "(on|off)",
		Fn:      cpuidleCmd,
	})

	shell.Add(shell.Cmd{
		Name:    "dma",
		Args:    1,
		Pattern: regexp.MustCompile(`^dma(?: (free|used))?$`),
		Help:    "show allocation of default DMA region",
		Syntax:  "(free|used)?",
		Fn:      dmaCmd,
	})
}

func haltCmd(console *shell.Interface, _ []string) (string, error) {
	fmt.Fprintf(console.Output, "Goodbye from %s/%s\n", runtime.GOOS, runtime.GOARCH)

	time.AfterFunc(
		100*time.Millisecond,
		func() { goos.Exit(0) },
	)

	return "halted", io.EOF
}

func cpuidleCmd(_ *shell.Interface, arg []string) (string, error) {
	once.Do(func() {
		idle = goos.Idle
	})

	switch arg[0] {
	case "on":
		goos.Idle = idle
	case "off":
		goos.Idle = nil
	}

	return "", nil
}

func dmaCmd(_ *shell.Interface, arg []string) (string, error) {
	var res []string

	if dma.Default() == nil {
		return "no default DMA region is present", nil
	}

	dump := func(blocks map[uint]uint, tag string) string {
		var r []string
		var t uint

		for addr, n := range blocks {
			t += n
			r = append(r, fmt.Sprintf("%#08x-%#08x %10d", addr, addr+n, n))
		}

		sort.Strings(r)
		r = append(r, fmt.Sprintf("%21s %10d bytes %s", "", t, tag))

		return strings.Join(r, "\n")
	}

	if arg[0] == "" || arg[0] == "free" {
		if blocks := dma.Default().FreeBlocks(); len(blocks) > 0 {
			res = append(res, dump(blocks, "free"))
		}
	}

	if arg[0] == "" || arg[0] == "used" {
		if blocks := dma.Default().UsedBlocks(); len(blocks) > 0 {
			res = append(res, dump(blocks, "used"))
		}
	}

	return strings.Join(res, "\n"), nil
}

func wakeTest() (tag string, res string) {
	start := time.Now()

	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTRAP)
	defer signal.Stop(c)

	go func() {
		time.Sleep(sleep)
		signal.Relay(syscall.SIGTRAP)
	}()

	if <-c != syscall.SIGTRAP {
		panic("unexpected signal")
	}

	tag = fmt.Sprintf("got signal after %v", time.Since(start))

	return
}

func memRegion() (start uint64, end uint64) {
	s, e := runtime.MemRegion()
	return uint64(s), uint64(e)
}
