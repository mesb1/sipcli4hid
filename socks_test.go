package main

import (
	"bytes"
	"testing"
)

func TestParseProxy(t *testing.T) {
	defer func() { socks.addr, socks.user, socks.pass = "", "", "" }()
	t.Setenv("PROXY_PASS", "env")
	if parseProxy("socks5://bob:p%40ss@10.0.0.1:1080") != nil || socks.pass != "p@ss" || socks.addr != "10.0.0.1:1080" {
		t.Fatal(socks)
	}
	if parseProxy("bob@host:1080") != nil || socks.pass != "env" {
		t.Fatal(socks)
	}
	if parseProxy("host:1080") != nil || socks.user != "" {
		t.Fatal(socks)
	}
	for _, bad := range []string{"host", "http://h:1", "socks5://:1080"} {
		if parseProxy(bad) == nil {
			t.Fatal(bad)
		}
	}
}

func TestSocksUDPHeader(t *testing.T) {
	b, err := socksAddr([]byte{0, 0, 0}, "1.2.3.4", 5060)
	if err != nil {
		t.Fatal(err)
	}
	data, a := socksParse(append(b, 'h', 'i'))
	if !bytes.Equal(data, []byte("hi")) || a.String() != "1.2.3.4:5060" {
		t.Fatal(data, a)
	}
	if _, a := socksParse(b[:6]); a != nil {
		t.Fatal("short packet accepted")
	}
}
