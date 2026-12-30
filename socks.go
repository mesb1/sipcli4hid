package main

// SOCKS5 client (RFC 1928, RFC 1929): CONNECT and UDP ASSOCIATE (-proxy).

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

var proxyFlag = flag.String("proxy", "", "SOCKS5 proxy [socks5://][user[:password]@]host:port (password: or PROXY_PASS)")

var socks struct{ addr, user, pass string } // addr "" = no proxy

func parseProxy(s string) error {
	if !strings.Contains(s, "://") {
		s = "socks5://" + s
	}
	u, err := url.Parse(s)
	// the URL is not repeated in errors: it may hold the password
	if err != nil || (u.Scheme != "socks5" && u.Scheme != "socks5h") || u.Hostname() == "" || u.Port() == "" {
		return errors.New("invalid -proxy, expected socks5://[user:password@]host:port")
	}
	socks.addr, socks.user, socks.pass = u.Host, "", ""
	if u.User != nil {
		socks.user = u.User.Username()
		var ok bool
		if socks.pass, ok = u.User.Password(); !ok {
			socks.pass = os.Getenv("PROXY_PASS")
		}
		if len(socks.user) == 0 || len(socks.user) > 255 || len(socks.pass) > 255 {
			return errors.New("invalid proxy user or password length")
		}
	}
	return nil
}

// socksRequest sends command cmd (1 CONNECT, 3 UDP ASSOCIATE) and returns the
// control connection and the address from the reply.
func socksRequest(cmd byte, host string, port int) (net.Conn, *net.UDPAddr, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	if bindIP != nil {
		d.LocalAddr = &net.TCPAddr{IP: bindIP}
	}
	c, err := d.Dial("tcp", socks.addr)
	if err != nil {
		return nil, nil, fmt.Errorf("proxy: %w", err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	bnd, err := socksHandshake(c, cmd, host, port)
	if err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("proxy: %w", err)
	}
	c.SetDeadline(time.Time{})
	return c, bnd, nil
}

func socksHandshake(c net.Conn, cmd byte, host string, port int) (*net.UDPAddr, error) {
	method := byte(0)
	if socks.user != "" {
		method = 2
	}
	if _, err := c.Write([]byte{5, 1, method}); err != nil {
		return nil, err
	}
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return nil, err
	}
	if b[0] != 5 || b[1] != method {
		return nil, errors.New("authentication method rejected (check the login in -proxy)")
	}
	if method == 2 {
		req := append([]byte{1, byte(len(socks.user))}, socks.user...)
		req = append(append(req, byte(len(socks.pass))), socks.pass...)
		if _, err := c.Write(req); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(c, b[:2]); err != nil {
			return nil, err
		}
		if b[1] != 0 {
			return nil, errors.New("wrong login or password")
		}
	}
	req, err := socksAddr([]byte{5, cmd, 0}, host, port)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return nil, err
	}
	if b[1] != 0 {
		if cmd == 3 && b[1] == 7 {
			return nil, errors.New("the proxy does not support UDP")
		}
		return nil, fmt.Errorf("request refused, code %d", b[1])
	}
	n := map[byte]int{1: 4, 4: 16}[b[3]]
	if b[3] == 3 {
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return nil, err
		}
		n = int(b[0])
	}
	if n == 0 {
		return nil, errors.New("invalid reply")
	}
	rest := make([]byte, n+2)
	if _, err := io.ReadFull(c, rest); err != nil {
		return nil, err
	}
	a := &net.UDPAddr{Port: int(binary.BigEndian.Uint16(rest[n:]))}
	if b[3] == 3 {
		if r, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(string(rest[:n]), "0")); err == nil {
			a.IP = r.IP
		}
	} else {
		a.IP = net.IP(rest[:n])
	}
	return a, nil
}

// socksAddr appends ATYP, address and port.
func socksAddr(b []byte, host string, port int) ([]byte, error) {
	if ip := net.ParseIP(host); ip.To4() != nil {
		b = append(append(b, 1), ip.To4()...)
	} else if ip != nil {
		b = append(append(b, 4), ip...)
	} else if len(host) > 0 && len(host) < 256 {
		b = append(append(b, 3, byte(len(host))), host...)
	} else {
		return nil, errors.New("invalid host name")
	}
	return binary.BigEndian.AppendUint16(b, uint16(port)), nil
}

func socksDial(hostport string) (net.Conn, *net.UDPAddr, error) {
	host, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, nil, err
	}
	port, err := strconv.ParseUint(p, 10, 16)
	if err != nil {
		return nil, nil, err
	}
	return socksRequest(1, host, int(port))
}

// udpConn is a UDP socket, direct or relayed by the proxy.
type udpConn interface {
	ReadFromUDP([]byte) (int, *net.UDPAddr, error)
	WriteToUDP([]byte, *net.UDPAddr) (int, error)
	SetReadDeadline(time.Time) error
	LocalAddr() net.Addr
	Close() error
}

type socksUDP struct {
	*net.UDPConn
	control net.Conn // the association lives as long as this connection
	relay   *net.UDPAddr
}

func socksAssociate() (*socksUDP, error) {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: bindIP})
	if err != nil {
		return nil, err
	}
	// 0.0.0.0:0: our address as the proxy sees it is not known in advance
	c, relay, err := socksRequest(3, "0.0.0.0", 0)
	if err != nil {
		u.Close()
		return nil, err
	}
	if relay.IP == nil || relay.IP.IsUnspecified() {
		relay.IP = c.RemoteAddr().(*net.TCPAddr).IP
	}
	s := &socksUDP{u, c, relay}
	go func() {
		io.Copy(io.Discard, c)
		u.Close() // unblocks readers
	}()
	return s, nil
}

func (s *socksUDP) Close() error {
	s.control.Close()
	return s.UDPConn.Close()
}

func (s *socksUDP) WriteToUDP(p []byte, a *net.UDPAddr) (int, error) {
	b, err := socksAddr([]byte{0, 0, 0}, a.IP.String(), a.Port)
	if err != nil {
		return 0, err
	}
	if _, err := s.UDPConn.WriteToUDP(append(b, p...), s.relay); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (s *socksUDP) ReadFromUDP(p []byte) (int, *net.UDPAddr, error) {
	buf := make([]byte, len(p)+22)
	for {
		n, from, err := s.UDPConn.ReadFromUDP(buf)
		if err != nil {
			return 0, nil, err
		}
		if !from.IP.Equal(s.relay.IP) || from.Port != s.relay.Port {
			continue
		}
		if data, src := socksParse(buf[:n]); src != nil {
			return copy(p, data), src, nil
		}
	}
}

// socksParse strips the UDP relay header; fragments are not supported.
func socksParse(b []byte) ([]byte, *net.UDPAddr) {
	if len(b) < 10 || b[2] != 0 {
		return nil, nil
	}
	n := map[byte]int{1: 4, 4: 16}[b[3]]
	if n == 0 || len(b) < 4+n+2 {
		return nil, nil
	}
	a := &net.UDPAddr{IP: append(net.IP{}, b[4:4+n]...), Port: int(binary.BigEndian.Uint16(b[4+n:]))}
	return b[6+n:], a
}
