// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Each way a TLS check can end: a handshake whose certificate isn't trusted
// (a self-signed one), a connection the server closes, one that opens but
// never answers, and one that's refused.
func TestTLSChecks(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	listen := func(serve func(net.Conn)) string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go serve(c)
			}
		}()
		return ln.Addr().String()
	}
	// Reads the ClientHello before closing: closing with it unread sends a
	// reset instead, which some runs saw first ("connection reset").
	closes := listen(func(c net.Conn) {
		c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		io.Copy(io.Discard, c)
		c.Close()
	})
	stalls := listen(func(c net.Conn) { time.Sleep(3 * time.Second); c.Close() })
	plain := listen(func(c net.Conn) {
		c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
		time.Sleep(time.Second)
		c.Close()
	})
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	refused := ln.Addr().String()
	ln.Close()

	was := tlsTimeout
	tlsTimeout = time.Second
	defer func() { tlsTimeout = was }()
	res := RunTLSChecks([]string{srv.Listener.Addr().String(), closes, stalls, plain, refused}, "")
	want := []struct {
		connected bool
		err       string
	}{{true, "certificate not trusted"}, {true, "connection closed"}, {true, "timed out"}, {true, "not TLS"}, {false, "connection refused"}}
	for i, w := range want {
		r := res[i]
		if i == 1 && r.Err == "connection aborted" { // Windows' word for it
			r.Err = "connection closed"
		}
		if r.OK || r.Connected != w.connected || r.Err != w.err {
			t.Errorf("check %d: %+v, want connected %v, %q", i, r, w.connected, w.err)
		}
	}
}
