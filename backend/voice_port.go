package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

// Voice on the app's own port. Some networks block LiveKit's media ports, but
// anyone reading this server's pages can reach the port they came from. So with
// the bundled LiveKit, media over TCP (ICE-TCP, still encrypted end to server by
// WebRTC) is accepted there too and passed on to LiveKit's TCP port. The app adds
// that route to the ones LiveKit offers (web/src/lib/voice-route.js).
//
// The first byte tells them apart: ICE-TCP starts with a packet length under 256
// (so a zero byte), TLS with 0x16, and plain HTTP with a letter.

const sniffTimeout = 10 * time.Second

type voicePortListener struct {
	net.Listener
	voiceAddr string // LiveKit's TCP media address
	conns     chan net.Conn
	done      chan struct{}
	once      sync.Once
	err       error // why accepting stopped, set before done closes
}

func newVoicePortListener(ln net.Listener, voiceAddr string) *voicePortListener {
	l := &voicePortListener{Listener: ln, voiceAddr: voiceAddr, conns: make(chan net.Conn), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *voicePortListener) run() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() || !errors.Is(err, net.ErrClosed) {
				log.Printf("accept: %v", err) // out of sockets, say: wait and go on
				time.Sleep(100 * time.Millisecond)
				continue
			}
			l.once.Do(func() { l.err = err; close(l.done) })
			return
		}
		go l.sort(c)
	}
}

func (l *voicePortListener) sort(c net.Conn) {
	first := make([]byte, 1)
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	if _, err := io.ReadFull(c, first); err != nil {
		c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	pc := &peekedConn{Conn: c, first: first}
	if first[0] == 0 {
		passOn(pc, l.voiceAddr)
		return
	}
	select {
	case l.conns <- pc:
	case <-l.done:
		c.Close()
	}
}

func (l *voicePortListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, l.err
	}
}

// peekedConn gives back the byte that was read to look at it.
type peekedConn struct {
	net.Conn
	first []byte
}

func (c *peekedConn) Read(b []byte) (int, error) {
	if len(c.first) > 0 && len(b) > 0 {
		n := copy(b, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func passOn(c net.Conn, addr string) {
	defer c.Close()
	up, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return
	}
	defer up.Close()
	done := make(chan struct{}, 2)
	cp := func(dst, src net.Conn) { _, _ = io.Copy(dst, src); done <- struct{}{} }
	go cp(up, c)
	go cp(c, up)
	<-done // either side hanging up ends both
}

// voiceTCPAddr is where LiveKit takes media over TCP. It ignores connections to
// 127.0.0.1, so this is the address this computer uses on its network.
func voiceTCPAddr(port int) string {
	ip := "127.0.0.1"
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil { // picks a route; sends nothing
		ip = c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
	} else if ips := localIPs(); len(ips) > 0 {
		ip = ips[0]
	}
	return fmt.Sprintf("%s:%d", ip, port)
}
