// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build usbarmory

package cmd

import (
	"fmt"
	"log/slog"

	"github.com/tropicsquare/libtropic-go/tropic01"
	"github.com/tropicsquare/libtropic-go/tropic01/keys"

	"github.com/usbarmory/tamago-example/shell"
	usbarmory "github.com/usbarmory/tamago/board/usbarmory/mk2"
)

func tropicCmd(_ *shell.Interface, arg []string) (res string, err error) {
	currentLogLevel := slog.SetLogLoggerLevel(slog.LevelDebug)
	defer slog.SetLogLoggerLevel(currentLogLevel)

	dev := tropic01.NewDevice(usbarmory.SE0)

	if err = dev.Init(); err != nil {
		return "", fmt.Errorf("could not initialize, %v", err)
	}

	if err = dev.Startup(tropic01.StartupReqReboot); err != nil {
		return "", fmt.Errorf("could not startup, %v", err)
	}

	if err = dev.SessionStart(keys.SH0PrivProd0[:], keys.SH0PubProd0[:], 0); err != nil {
		return "", fmt.Errorf("could not start session, %v", err)
	}
	defer dev.SessionAbort()

	id, err := dev.GetInfoChipID()

	if err != nil {
		return "", fmt.Errorf("could not identify chip, %v", err)
	}

	req := "Hello TROPIC01!"
	resp, err := dev.Ping([]byte(req))

	if err != nil {
		return "", fmt.Errorf("error response, %v", err)
	}

	return fmt.Sprintf("CHIP_ID %x\n-> %q\n-< %q", id, req, resp), nil
}
