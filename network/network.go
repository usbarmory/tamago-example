// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build imx8mpevk || mx6ullevk || usbarmory || cloud_hypervisor || firecracker || microvm || gcp || wasm

package network

import (
	"fmt"
	"log"
	"net"
	"runtime"

	// maintained set of TLS roots for any potential TLS client requests
	_ "golang.org/x/crypto/x509roots/fallback"

	"gvisor.dev/gvisor/pkg/tcpip/stack"

	"github.com/usbarmory/go-net"
)

// The primary interface TCP/IP networking is configured with the following
// parameters.
var (
	Banner   = fmt.Sprintf("%s/%s (%s)", runtime.GOOS, runtime.GOARCH, runtime.Version())
	MAC      = "1a:55:89:a2:69:41"
	Netmask  = "255.255.255.0"
	CIDR     = "/24"
	IP       = "10.0.0.1"
	Gateway  = "10.0.0.2"
	Resolver = "8.8.8.8:53"
)

// On targets with two interfaces (e.g. USB and Ethernet) a single gVisor stack
// is shared, the secondary interface (e.g. USB) gets a separate address and it
// is treated as private (e.g. no default route).
var (
	PrivateIP   = "10.0.1.1"
	sharedStack *stack.Stack
)

func bindServices(s gnet.Stack, newConsole newShellFn) (err error) {
	// hook interface into Go runtime
	setDefaultNS([]string{Resolver})
	net.SocketFunc = s.Socket

	if newConsole != nil {
		listenerSSH, err := net.Listen("tcp4", ":22")

		if err != nil {
			return fmt.Errorf("could not initialize SSH listener, %v", err)
		}

		StartSSHServer(listenerSSH, newConsole)
	}

	listenerHTTP, err := net.Listen("tcp4", ":80")

	if err != nil {
		return fmt.Errorf("could not initialize HTTP listener, %v", err)
	}

	listenerHTTPS, err := net.Listen("tcp4", ":443")

	if err != nil {
		return fmt.Errorf("could not initialize HTTP listener, %v", err)
	}

	SetupStaticWebAssets(Banner)

	StartWebServer(listenerHTTP, false)
	StartWebServer(listenerHTTPS, true)

	return
}

func initStack(newConsole newShellFn, dev gnet.NetworkDevice, services bool) (iface *gnet.Interface, err error) {
	iface = &gnet.Interface{
		NetworkDevice: dev,
		Stack:         newStack(),
	}

	// shared stack only supports gVisor for now
	if sharedStack != nil {
		iface.Stack = &gnet.GVisorStack{
			Stack: sharedStack,
			NICID: gnet.NICID,
		}
	}

	if err := iface.Init(IP+CIDR, MAC, Gateway); err != nil {
		return nil, fmt.Errorf("could not initialize stack, %v", err)
	}

	iface.HandleStackErr = func(err error, tx bool) {
		log.Printf("network stack error (tx:%v), %v", tx, err)
	}

	iface.Stack.EnableICMP()

	if services {
		err = bindServices(iface.Stack, newConsole)
	}

	return
}
