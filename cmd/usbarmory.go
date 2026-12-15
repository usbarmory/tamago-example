// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build usbarmory

package cmd

import (
	"time"

	"github.com/usbarmory/tamago-example/shell"
	usbarmory "github.com/usbarmory/tamago/board/usbarmory/mk2"
	"github.com/usbarmory/tamago/soc/nxp/imx6ul"
)

var (
	boardModel uint32
	boardName  string
)

func init() {
	boardModel, boardName = usbarmory.Model()
	Terminal = usbarmory.UART2

	if !imx6ul.Native {
		return
	}

	I2C = append(I2C, usbarmory.I2C1)

	switch boardModel {
	case usbarmory.BETA, usbarmory.GAMMA, usbarmory.DELTA:
		// On these models the standard serial console (UART2) is
		// exposed through the debug accessory, which needs to be
		// enabled.
		debugConsole, _ := usbarmory.DetectDebugAccessory(250 * time.Millisecond)
		<-debugConsole

		usbarmory.BLE.Init()

		MMC = append(MMC, usbarmory.SD)
	}

	if boardModel == usbarmory.DELTA {
		shell.Add(shell.Cmd{
			Name:    "tropic",
			Help:    "identify TROPIC01 secure element",
			Fn:      tropicCmd,
		})
	}

	MMC = append(MMC, usbarmory.MMC)
}

func rebootCmd(_ *shell.Interface, _ []string) (_ string, _ error) {
	usbarmory.Reset()
	return
}

func HasNetwork() (usb bool, eth bool) {
	return imx6ul.Native, boardName == "UA-MKII-LAN"
}
