// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build mx6ullevk || usbarmory

package network

import (
	"fmt"
	"log"
	"net"
	"runtime/goos"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/stack"

	"github.com/usbarmory/tamago/arm"
	"github.com/usbarmory/tamago/arm/gic"
	"github.com/usbarmory/tamago/soc/nxp/enet"
	"github.com/usbarmory/tamago/soc/nxp/imx6ul"
	"github.com/usbarmory/tamago/soc/nxp/usb"

	"github.com/usbarmory/go-net"
)

func handleEthernetInterrupt(eth *enet.ENET, iface *gnet.Interface, buf []byte) {
	for {
		if n, err := eth.Receive(buf); err != nil || n == 0 {
			return
		}

		iface.Stack.RecvInboundPacket(buf)
		eth.ClearInterrupt(enet.IRQ_RXF)
	}
}

func startInterruptHandler(usb *usb.USB, eth *enet.ENET, iface *gnet.Interface) {
	var buf []byte

	imx6ul.GIC.Init()
	imx6ul.GIC.EnableInterrupt(arm.TIMER_IRQ)

	if usb != nil {
		imx6ul.GIC.EnableInterrupt(usb.IRQ)
	}

	if eth != nil {
		buf = make([]byte, gnet.EthernetMaximumSize+gnet.MTU)
		imx6ul.GIC.EnableInterrupt(eth.IRQ)
	}

	isr := func() {
		irq := imx6ul.GIC.GetInterrupt()

		switch {
		case irq == arm.TIMER_IRQ:
			imx6ul.ARM.SetAlarm(0)
		case usb != nil && irq == usb.IRQ:
			handleUSBInterrupt(usb)
		case eth != nil && irq == eth.IRQ:
			handleEthernetInterrupt(eth, iface, buf)
		case irq == gic.Spurious:
			print("spurious IRQ\n")
		default:
			log.Printf("internal error, unexpected IRQ %d", irq)
		}
	}

	// optimize CPU idle management as IRQs are enabled
	goos.Idle = func(pollUntil int64) {
		if pollUntil == 0 {
			return
		}

		imx6ul.ARM.SetAlarm(pollUntil)
		imx6ul.ARM.Idle()
	}

	imx6ul.ARM.ServiceInterrupts(isr)
}

func Init(newConsole newShellFn, hasUSB bool, hasEth bool, nic **enet.ENET) (err error) {
	var usb *usb.USB
	var eth *enet.ENET
	var iface *gnet.Interface

	switch {
	// Ethernet (NIC 1 - Public), USB (NIC 2 - Private)
	case hasEth && hasUSB:
		// Both interfaces share a single gVisor stack, default IP and
		// Gateway are set on Ethernet.
		//
		// The stack selection build tag is ignored as lneto stacks
		// support a single address.
		s := stack.New(gnet.DefaultStackOptions)

		usbStack := &gnet.GVisorStack{
			Stack: s,
			NICID: gnet.NICID + 1,
		}

		iface = &gnet.Interface{
			Stack: usbStack,
		}

		if err = iface.Init(PrivateIP+CIDR, MAC, ""); err != nil {
			return fmt.Errorf("could not start USB network, %v", err)
		}

		// keep the default route on Ethernet
		usbStack.Stack.RemoveRoutes(func(r tcpip.Route) bool {
			return r.NIC == usbStack.NICID && r.Destination.Prefix() == 0
		})

		if err = initEthernetOverUSB(imx6ul.USB1, usbStack); err != nil {
			return fmt.Errorf("could not initialize Ethernet over USB, %v", err)
		}

		usb = imx6ul.USB1
		sharedStack = usbStack.Stack
	case hasUSB:
		usb = imx6ul.USB1

		if iface, err = initStack(newConsole, nil, true); err != nil {
			return fmt.Errorf("could not start network stack, %v", err)
		}

		if err = initEthernetOverUSB(usb, iface.Stack); err != nil {
			return fmt.Errorf("could not initialize Ethernet over USB, %v", err)
		}
	}

	if hasEth {
		eth = imx6ul.ENET2

		if !imx6ul.Native {
			eth = imx6ul.ENET1
		}

		*nic = eth
		eth.MAC, _ = net.ParseMAC(MAC)

		if err = eth.Init(); err != nil {
			return fmt.Errorf("could not initialize Ethernet, %v", err)
		}

		if iface, err = initStack(newConsole, eth, true); err != nil {
			return fmt.Errorf("could not start network stack, %v", err)
		}

		eth.Start()
		eth.EnableInterrupt(enet.IRQ_RXF)
	}

	startInterruptHandler(usb, eth, iface)

	return
}
