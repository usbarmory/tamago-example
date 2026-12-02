// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build wasm

package network

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"syscall/js"
	"time"
)

// Browsers do not permit direct socket access, the wasm target therefore
// runs the same TCP/IP stack used on bare metal and exchanges its Ethernet
// frames over a WebSocket with a relay providing user space NAT networking,
// with the gateway (10.0.0.2) also acting as DNS server (see
// tools/browser/serve.go).
//
// The stack is attached to the Go runtime through net.SocketFunc, which on
// GOOS=js is added to the standard library by a build overlay (see
// tools/browser/net).

// RelayEnv is the environment variable which holds the WebSocket relay URL.
const RelayEnv = "NET_RELAY"

func init() {
	// DNS requests are served by the relay gateway
	Resolver = Gateway + ":53"
}

// WebSocketNIC implements a gnet.NetworkDevice transmitting and receiving
// Ethernet frames as WebSocket binary messages.
type WebSocketNIC struct {
	// URL is the WebSocket relay address
	URL string

	ws     js.Value
	rx     chan []byte
	ctx    context.Context
	cancel context.CancelFunc
	funcs  []js.Func
}

// Init connects to the WebSocket relay.
func (nic *WebSocketNIC) Init(timeout time.Duration) (err error) {
	ws := js.Global().Get("WebSocket")

	if !ws.Truthy() {
		return errors.New("WebSocket API unavailable")
	}

	open := make(chan error, 1)

	nic.ctx, nic.cancel = context.WithCancel(context.Background())
	nic.rx = make(chan []byte, 512)

	if err = try(func() { nic.ws = ws.New(nic.URL) }); err != nil {
		return
	}

	nic.ws.Set("binaryType", "arraybuffer")

	// JavaScript callbacks must not block, frames are dropped when the
	// receive queue is full as a NIC would do with its ring buffer.
	nic.on("open", func(_ js.Value) {
		open <- nil
	})

	nic.on("message", func(ev js.Value) {
		data := js.Global().Get("Uint8Array").New(ev.Get("data"))
		buf := make([]byte, data.Length())
		js.CopyBytesToGo(buf, data)

		select {
		case nic.rx <- buf:
		default:
		}
	})

	nic.on("close", func(_ js.Value) {
		select {
		case open <- fmt.Errorf("could not connect to %s", nic.URL):
		default:
		}

		nic.cancel()
	})

	select {
	case err = <-open:
	case <-time.After(timeout):
		err = fmt.Errorf("timeout connecting to %s", nic.URL)
	}

	if err != nil {
		nic.Close()
	}

	return
}

// try converts JavaScript exceptions into errors.
func try(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()

	fn()

	return
}

func (nic *WebSocketNIC) on(event string, fn func(ev js.Value)) {
	f := js.FuncOf(func(_ js.Value, args []js.Value) any {
		fn(args[0])
		return nil
	})

	nic.funcs = append(nic.funcs, f)
	nic.ws.Set("on" + event, f)
}

// Close disconnects from the WebSocket relay.
func (nic *WebSocketNIC) Close() {
	nic.cancel()
	nic.ws.Call("close")
}

// Receive receives a single Ethernet frame, it blocks until one is available
// to let the Go runtime yield to the browser event loop.
func (nic *WebSocketNIC) Receive(buf []byte) (n int, err error) {
	select {
	case frame := <-nic.rx:
		return copy(buf, frame), nil
	case <-nic.ctx.Done():
		return 0, nic.ctx.Err()
	}
}

// Transmit transmits a single Ethernet frame.
func (nic *WebSocketNIC) Transmit(buf []byte) (err error) {
	if nic.ctx.Err() != nil {
		return nic.ctx.Err()
	}

	data := js.Global().Get("Uint8Array").New(len(buf))
	js.CopyBytesToJS(data, buf)

	return try(func() { nic.ws.Call("send", data) })
}

// setDefaultNS configures the resolver, as GOOS=js lacks net.SetDefaultNS.
func setDefaultNS(servers []string) {
	var conf strings.Builder

	for _, s := range servers {
		host, _, _ := net.SplitHostPort(s)
		fmt.Fprintf(&conf, "nameserver %s\n", host)
	}

	os.MkdirAll("/etc", 0755)
	os.WriteFile("/etc/resolv.conf", []byte(conf.String()), 0644)
}

func start(newConsole newShellFn, nic *interface{}) (err error) {
	dev := &WebSocketNIC{
		URL: os.Getenv(RelayEnv),
	}

	if err = dev.Init(10 * time.Second); err != nil {
		return
	}

	*nic = dev

	iface, err := initStack(newConsole, dev, true)

	if err != nil {
		return fmt.Errorf("could not start network stack, %v", err)
	}

	go func() {
		iface.Start(dev.ctx)
		log.Printf("network relay disconnected")
	}()

	log.Printf("network started %s%s via %s", IP, CIDR, dev.URL)

	return
}

// Init starts networking through the WebSocket relay and the local console.
func Init(newConsole newShellFn, _ bool, _ bool, nic *interface{}) (_ error) {
	if err := start(newConsole, nic); err != nil {
		log.Printf("network unavailable, %v", err)
	}

	newConsole().Start(true)

	return
}
