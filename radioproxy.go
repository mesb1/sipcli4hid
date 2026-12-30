package main

// ffmpeg cannot use SOCKS, so -radio with -proxy goes through a small HTTP
// proxy on the loopback interface that forwards to the SOCKS5 proxy.

import (
	"bufio"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

var radioEnv []string // environment of ffmpeg, nil = inherited

func startRadioProxy() error {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	secret := token() // other local users must not use our proxy
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("radio:"+secret))
	for _, e := range os.Environ() {
		if name, _, _ := strings.Cut(e, "="); !strings.EqualFold(name, "http_proxy") && !strings.EqualFold(name, "no_proxy") {
			radioEnv = append(radioEnv, e)
		}
	}
	radioEnv = append(radioEnv, "http_proxy=http://radio:"+secret+"@"+l.Addr().String())
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go forwardHTTP(c, want)
		}
	}()
	return nil
}

func forwardHTTP(c net.Conn, auth string) {
	defer c.Close()
	r := bufio.NewReader(c)
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	c.SetReadDeadline(time.Time{})
	if req.Header.Get("Proxy-Authorization") != auth {
		io.WriteString(c, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"sipcli4hid\"\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	target := req.Host
	if _, _, err := net.SplitHostPort(target); err != nil {
		target = net.JoinHostPort(strings.Trim(target, "[]"), "80")
	}
	up, _, err := socksDial(target)
	if err != nil {
		io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		return
	}
	defer up.Close()
	if req.Method == http.MethodConnect {
		io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
	} else {
		// Bytes are copied as they are afterwards, so "ICY 200 OK" streams work too.
		req.Header.Del("Proxy-Authorization")
		req.Close = true
		if err := req.Write(up); err != nil {
			return
		}
	}
	go func() {
		io.Copy(up, r)
		up.Close()
	}()
	io.Copy(c, up)
}
