// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

//go:build ignore

// HTTP server for the browser target build directory, with network relay.
//
//	go run tools/browser/serve.go -d browser -l 127.0.0.1:8080
//
// Browsers do not permit direct socket access, the browser target therefore
// exchanges Ethernet frames over a WebSocket (/net) with this server, which
// provides user space NAT networking (similar to QEMU user networking) through
// its own TCP/IP stack acting as gateway:
//
//   - 10.0.0.1 browser, 10.0.0.2 gateway and DNS server
//   - outgoing TCP and UDP connections are made from this host
//   - connections to 10.0.0.2 are made to this host loopback (127.0.0.1)
//   - incoming connections are forwarded from host ports (see -fwd)
//
// No privileges or host network configuration are required.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/websocket"

	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"

	"github.com/usbarmory/go-net"
)

const (
	guestIP    = "10.0.0.1"
	gatewayIP  = "10.0.0.2"
	gatewayNet = gatewayIP + "/24"
	gatewayMAC = "1a:55:89:a2:69:42"

	dialTimeout = 10 * time.Second
	udpTimeout  = 2 * time.Minute
)

var gateway = tcpip.AddrFrom4(netip.MustParseAddr(gatewayIP).As4())

// forwards represents host to browser TCP port forwarding rules.
type forwards []string

func (f *forwards) String() string {
	return strings.Join(*f, ",")
}

func (f *forwards) Set(v string) error {
	if v == "" {
		*f = nil
		return nil
	}

	*f = append(*f, v)

	return nil
}

// wsNIC implements gnet.NetworkDevice over a WebSocket connection.
type wsNIC struct {
	sync.Mutex

	conn *websocket.Conn
	rx   chan []byte
	ctx  context.Context
}

func (nic *wsNIC) Receive(buf []byte) (int, error) {
	select {
	case frame := <-nic.rx:
		return copy(buf, frame), nil
	case <-nic.ctx.Done():
		return 0, nic.ctx.Err()
	}
}

func (nic *wsNIC) Transmit(buf []byte) error {
	nic.Lock()
	defer nic.Unlock()

	return websocket.Message.Send(nic.conn, buf)
}

// relay manages the network of browser connections, each having its own
// gateway stack.
type relay struct {
	sync.Mutex
	active *gnet.GVisorStack
}

func hostAddr(addr tcpip.Address, port uint16) string {
	host := addr.String()

	if addr == gateway {
		host = "127.0.0.1"
	}

	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

func splice(a, b net.Conn) {
	done := make(chan struct{})

	go func() {
		io.Copy(a, b)
		a.Close()
		close(done)
	}()

	io.Copy(b, a)
	b.Close()
	<-done
}

func forwardTCP(r *tcp.ForwarderRequest) {
	id := r.ID()
	out, err := net.DialTimeout("tcp", hostAddr(id.LocalAddress, id.LocalPort), dialTimeout)

	if err != nil {
		r.Complete(true)
		return
	}

	var wq waiter.Queue
	ep, tcpErr := r.CreateEndpoint(&wq)

	if tcpErr != nil {
		out.Close()
		r.Complete(true)
		return
	}

	r.Complete(false)

	splice(gonet.NewTCPConn(&wq, ep), out)
}

func relayUDP(in, out net.Conn) {
	pump := func(dst, src net.Conn) {
		buf := make([]byte, 65536)

		defer in.Close()
		defer out.Close()

		for {
			src.SetReadDeadline(time.Now().Add(udpTimeout))
			n, err := src.Read(buf)

			if err != nil {
				return
			}

			if _, err = dst.Write(buf[:n]); err != nil {
				return
			}
		}
	}

	go pump(out, in)
	pump(in, out)
}

// serveDNS answers A/AAAA queries through the host resolver.
func serveDNS(conn net.Conn) {
	defer conn.Close()

	buf := make([]byte, 65536)

	for {
		conn.SetReadDeadline(time.Now().Add(udpTimeout))
		n, err := conn.Read(buf)

		if err != nil {
			return
		}

		if res, err := resolve(buf[:n]); err == nil {
			conn.Write(res)
		}
	}
}

func resolve(query []byte) ([]byte, error) {
	var p dnsmessage.Parser

	hdr, err := p.Start(query)

	if err != nil {
		return nil, err
	}

	q, err := p.Question()

	if err != nil {
		return nil, err
	}

	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:                 hdr.ID,
		Response:           true,
		RecursionDesired:   hdr.RecursionDesired,
		RecursionAvailable: true,
	})

	b.EnableCompression()

	var ips []net.IP
	var network string

	switch q.Type {
	case dnsmessage.TypeA:
		network = "ip4"
	case dnsmessage.TypeAAAA:
		network = "ip6"
	}

	if network != "" {
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
		ips, err = net.DefaultResolver.LookupIP(ctx, network, strings.TrimSuffix(q.Name.String(), "."))
		cancel()

		var dnsErr *net.DNSError

		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			b = dnsmessage.NewBuilder(nil, dnsmessage.Header{
				ID:                 hdr.ID,
				Response:           true,
				RecursionDesired:   hdr.RecursionDesired,
				RecursionAvailable: true,
				RCode:              dnsmessage.RCodeNameError,
			})
		} else if err != nil {
			return nil, err
		}
	}

	b.StartQuestions()
	b.Question(q)
	b.StartAnswers()

	rh := dnsmessage.ResourceHeader{Name: q.Name, Class: dnsmessage.ClassINET, TTL: 60}

	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil && q.Type == dnsmessage.TypeA {
			b.AResource(rh, dnsmessage.AResource{A: [4]byte(ip4)})
		} else if ip6 := ip.To16(); ip6 != nil && q.Type == dnsmessage.TypeAAAA {
			b.AAAAResource(rh, dnsmessage.AAAAResource{AAAA: [16]byte(ip6)})
		}
	}

	return b.Finish()
}

func forwardUDP(r *udp.ForwarderRequest) bool {
	id := r.ID()

	var wq waiter.Queue
	ep, tcpErr := r.CreateEndpoint(&wq)

	if tcpErr != nil {
		return true
	}

	in := gonet.NewUDPConn(&wq, ep)

	if id.LocalAddress == gateway && id.LocalPort == 53 {
		go serveDNS(in)
		return true
	}

	out, err := net.Dial("udp", hostAddr(id.LocalAddress, id.LocalPort))

	if err != nil {
		in.Close()
		return true
	}

	go relayUDP(in, out)

	return true
}

func (r *relay) handle(conn *websocket.Conn) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	nic := &wsNIC{
		conn: conn,
		rx:   make(chan []byte, 512),
		ctx:  ctx,
	}

	s := gnet.NewGVisorStack(1)

	iface := &gnet.Interface{
		NetworkDevice: nic,
		Stack:         s,
	}

	if err := iface.Init(gatewayNet, gatewayMAC, ""); err != nil {
		log.Printf("could not initialize stack, %v", err)
		return
	}

	defer s.Stack.Close()

	// accept and originate traffic for any address
	s.Stack.SetPromiscuousMode(s.NICID, true)
	s.Stack.SetSpoofing(s.NICID, true)

	tcpFwd := tcp.NewForwarder(s.Stack, 0, 1024, func(r *tcp.ForwarderRequest) { go forwardTCP(r) })
	s.Stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcpFwd.HandlePacket)

	udpFwd := udp.NewForwarder(s.Stack, forwardUDP)
	s.Stack.SetTransportProtocolHandler(udp.ProtocolNumber, udpFwd.HandlePacket)

	r.Lock()
	r.active = s
	r.Unlock()

	go iface.Start(ctx)

	log.Printf("network relay connected (%s)", conn.Request().RemoteAddr)

	for {
		var frame []byte

		if err := websocket.Message.Receive(conn, &frame); err != nil {
			break
		}

		select {
		case nic.rx <- frame:
		default:
			// queue full, drop as a NIC would do
		}
	}

	r.Lock()

	if r.active == s {
		r.active = nil
	}

	r.Unlock()

	log.Printf("network relay disconnected (%s)", conn.Request().RemoteAddr)
}

// forward accepts host connections and forwards them to the browser.
func (r *relay) forward(rule string) error {
	i := strings.LastIndex(rule, "-")

	if i < 0 {
		return fmt.Errorf("invalid forwarding rule %q, expected <host addr>:<port>-<port>", rule)
	}

	port, err := strconv.ParseUint(rule[i+1:], 10, 16)

	if err != nil {
		return fmt.Errorf("invalid forwarding rule %q, %v", rule, err)
	}

	l, err := net.Listen("tcp", rule[:i])

	if err != nil {
		return err
	}

	dst := tcpip.FullAddress{
		NIC:  1,
		Addr: tcpip.AddrFrom4(netip.MustParseAddr(guestIP).As4()),
		Port: uint16(port),
	}

	log.Printf("forwarding %s to %s:%d", l.Addr(), guestIP, port)

	go func() {
		for {
			c, err := l.Accept()

			if err != nil {
				log.Fatal(err)
			}

			r.Lock()
			s := r.active
			r.Unlock()

			if s == nil {
				c.Close()
				continue
			}

			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
				defer cancel()

				guest, err := gonet.DialContextTCP(ctx, s.Stack, dst, ipv4.ProtocolNumber)

				if err != nil {
					c.Close()
					return
				}

				splice(c, guest)
			}()
		}
	}()

	return nil
}

func sameOrigin(config *websocket.Config, req *http.Request) (err error) {
	if config.Origin, err = websocket.Origin(config, req); err != nil {
		return
	}

	if config.Origin == nil || config.Origin.Host != req.Host {
		return fmt.Errorf("invalid origin %v", config.Origin)
	}

	return
}

func main() {
	fwd := forwards{"127.0.0.1:2222-22", "127.0.0.1:8081-80", "127.0.0.1:8443-443"}

	dir := flag.String("d", "browser", "directory to serve")
	addr := flag.String("l", "127.0.0.1:8080", "listen address")
	enable := flag.Bool("net", true, "enable network relay")
	flag.Var(&fwd, "fwd", "forward host TCP address to browser port (<addr>:<port>-<port>), repeatable, empty to disable")
	flag.Parse()

	config := map[string]string{}
	fs := http.FileServer(http.Dir(*dir))

	if *enable {
		r := &relay{}

		for _, rule := range fwd {
			if err := r.forward(rule); err != nil {
				log.Fatal(err)
			}
		}

		// only accept pages served by this server, as browsers permit
		// cross-origin WebSocket connections
		http.Handle("/net", websocket.Server{
			Handler:   r.handle,
			Handshake: sameOrigin,
		})

		config["relay"] = "net"
	}

	// network configuration for the page loader
	http.HandleFunc("/config.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		json.NewEncoder(w).Encode(config)
	})

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// always fetch the latest build
		w.Header().Set("Cache-Control", "no-cache")
		fs.ServeHTTP(w, r)
	})

	log.Printf("serving %s at http://%s", *dir, *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
