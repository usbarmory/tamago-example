// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build js

// This file is added to the standard library net package, through a build
// overlay, for the tamago-example browser target (see tools/browser/net).
//
// On GOOS=js the net package implements an in-process fake network, this file
// adds a hook, matching GOOS=tamago net.SocketFunc, to provide sockets for
// non-loopback addresses from an external implementation (e.g. a user space
// TCP/IP stack).
//
// Externally provided connections are bridged to regular fake network sockets,
// so that the rest of the net package is unaffected.

package net

import (
	"context"
	"io"
	"syscall"
	"time"
)

// SocketFunc, when set, provides network sockets for non-loopback addresses,
// the returned interface must match the requested socket and be either
// [net.Conn] or [net.Listener].
//
// TCP connections and listeners as well as connected UDP sockets are
// supported, unconnected UDP sockets are not hooked.
var SocketFunc func(ctx context.Context, net string, family, sotype int, laddr, raddr Addr) (interface{}, error)

// UDPIdleTimeout represents the inactivity time after which hooked UDP
// sockets are released.
var UDPIdleTimeout = 2 * time.Minute

type socketHookKey struct{}

// internal sockets, used to implement the bridge, must never be hooked
func noHook(ctx context.Context) context.Context {
	return context.WithValue(ctx, socketHookKey{}, true)
}

func isLoopback(sa sockaddr) bool {
	switch a := sa.(type) {
	case *TCPAddr:
		return a != nil && a.IP.IsLoopback()
	case *UDPAddr:
		return a != nil && a.IP.IsLoopback()
	}

	// unix sockets and unknown types remain local
	return true
}

func toAddr(sa sockaddr) Addr {
	switch a := sa.(type) {
	case *TCPAddr:
		if a == nil {
			return nil
		}
	case *UDPAddr:
		if a == nil {
			return nil
		}
	case nil:
		return nil
	}

	return sa
}

func loopback(family int) IP {
	if family == syscall.AF_INET6 {
		return IPv6loopback
	}

	return IPv4(127, 0, 0, 1)
}

// hookSocket is invoked by socket() (see net_fake.go).
func hookSocket(ctx context.Context, net string, family, sotype int, laddr, raddr sockaddr) (fd *netFD, ok bool, err error) {
	if SocketFunc == nil || ctx.Value(socketHookKey{}) != nil {
		return
	}

	raddr, _ = toAddr(raddr).(sockaddr)
	laddr, _ = toAddr(laddr).(sockaddr)

	switch {
	case raddr != nil && !isLoopback(raddr) && sotype == syscall.SOCK_STREAM:
		fd, err = hookDialTCP(ctx, net, family, laddr, raddr)
	case raddr != nil && !isLoopback(raddr) && sotype == syscall.SOCK_DGRAM:
		fd, err = hookDialUDP(ctx, net, family, laddr, raddr)
	case raddr == nil && sotype == syscall.SOCK_STREAM && (laddr == nil || !isLoopback(laddr)):
		fd, err = hookListenTCP(ctx, net, family, laddr)
	default:
		return
	}

	return fd, true, err
}

func closeAny(c interface{}) {
	if c, ok := c.(io.Closer); ok {
		c.Close()
	}
}

// bridge copies data between a fake network socket and a hooked connection
// until either side is closed.
func bridge(fd *netFD, c Conn) {
	done := make(chan struct{})

	go func() {
		defer close(done)

		if _, err := io.Copy(c, fd); err != nil {
			c.Close()
			fd.Close()
		} else if cw, ok := c.(interface{ CloseWrite() error }); ok {
			cw.CloseWrite()
		} else {
			c.Close()
		}
	}()

	if _, err := io.Copy(fd, c); err != nil {
		fd.Close()
		c.Close()
	} else {
		fd.closeWrite()
	}

	<-done

	fd.Close()
	c.Close()
}

func hookDialTCP(ctx context.Context, net string, family int, laddr, raddr sockaddr) (fd *netFD, err error) {
	c, err := SocketFunc(ctx, net, family, syscall.SOCK_STREAM, toAddr(laddr), raddr)

	if err != nil {
		return
	}

	conn, ok := c.(Conn)

	if !ok {
		closeAny(c)
		return nil, syscall.EINVAL
	}

	ctx = noHook(ctx)

	// in-process listener to obtain a connected pair of fake sockets
	ln, err := socket(ctx, net, family, syscall.SOCK_STREAM, 0, false, &TCPAddr{IP: loopback(family)}, nil, nil)

	if err != nil {
		conn.Close()
		return
	}

	defer ln.Close()

	if fd, err = socket(ctx, net, family, syscall.SOCK_STREAM, 0, false, nil, ln.laddr.(sockaddr), nil); err != nil {
		conn.Close()
		return
	}

	peer, err := ln.accept()

	if err != nil {
		fd.Close()
		conn.Close()
		return nil, err
	}

	go bridge(peer, conn)

	fd.laddr = conn.LocalAddr()
	fd.raddr = conn.RemoteAddr()

	return
}

func hookDialUDP(ctx context.Context, net string, family int, laddr, raddr sockaddr) (fd *netFD, err error) {
	c, err := SocketFunc(ctx, net, family, syscall.SOCK_DGRAM, toAddr(laddr), raddr)

	if err != nil {
		return
	}

	conn, ok := c.(Conn)

	if !ok {
		closeAny(c)
		return nil, syscall.EINVAL
	}

	ctx = noHook(ctx)

	// in-process packet socket relaying datagrams from/to the hooked one
	relay, err := socket(ctx, net, family, syscall.SOCK_DGRAM, 0, false, &UDPAddr{IP: loopback(family)}, nil, nil)

	if err != nil {
		conn.Close()
		return
	}

	if fd, err = socket(ctx, net, family, syscall.SOCK_DGRAM, 0, false, nil, relay.laddr.(sockaddr), nil); err != nil {
		relay.Close()
		conn.Close()
		return
	}

	// the local address must be preserved as it is used for delivery
	local := fd.laddr.(*UDPAddr)
	sa, err := local.sockaddr(family)

	if err != nil {
		fd.Close()
		relay.Close()
		conn.Close()
		return nil, err
	}

	stop := func() {
		relay.Close()
		conn.Close()
	}

	go func() {
		defer stop()
		buf := make([]byte, 65536)

		for {
			relay.SetReadDeadline(time.Now().Add(UDPIdleTimeout))
			n, _, err := relay.readFrom(buf)

			if err != nil {
				return
			}

			if _, err = conn.Write(buf[:n]); err != nil {
				return
			}
		}
	}()

	go func() {
		defer stop()
		buf := make([]byte, 65536)

		for {
			conn.SetReadDeadline(time.Now().Add(UDPIdleTimeout))
			n, err := conn.Read(buf)

			if err != nil {
				return
			}

			if _, err = relay.writeTo(buf[:n], sa); err != nil {
				return
			}
		}
	}()

	return
}

func hookListenTCP(ctx context.Context, net string, family int, laddr sockaddr) (fd *netFD, err error) {
	nctx := noHook(ctx)

	// regular fake listener, also reachable in-process
	if fd, err = socket(nctx, net, family, syscall.SOCK_STREAM, 0, false, laddr, nil, nil); err != nil {
		return
	}

	target := fd.laddr.(*TCPAddr)
	hookAddr := &TCPAddr{Port: target.Port}

	if a, ok := laddr.(*TCPAddr); ok {
		hookAddr.IP = a.IP
		hookAddr.Zone = a.Zone
	}

	c, err := SocketFunc(ctx, net, family, syscall.SOCK_STREAM, hookAddr, nil)

	if err != nil {
		fd.Close()
		return nil, err
	}

	l, ok := c.(Listener)

	if !ok {
		closeAny(c)
		fd.Close()
		return nil, syscall.EINVAL
	}

	// report the hooked address, the fake one remains registered for
	// in-process connections
	fd.laddr = l.Addr()

	go func() {
		defer l.Close()

		for {
			conn, err := l.Accept()

			if err != nil {
				return
			}

			// present the actual remote address to the accepting side
			raddr, _ := conn.RemoteAddr().(*TCPAddr)
			peer, err := socket(noHook(context.Background()), net, family, syscall.SOCK_STREAM, 0, false, raddr, target, nil)

			if err != nil {
				peer, err = socket(noHook(context.Background()), net, family, syscall.SOCK_STREAM, 0, false, nil, target, nil)
			}

			if err != nil {
				// fake listener closed
				conn.Close()
				return
			}

			go bridge(peer, conn)
		}
	}()

	return
}
