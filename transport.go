package main

// SIP transport: UDP (default) or TCP (-tcp).

import (
	"bufio"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"time"
)

var (
	useTCP    = flag.Bool("tcp", false, "SIP over TCP instead of UDP")
	userAgent = flag.String("user-agent", "sipcli4hid", `SIP User-Agent header ("" = do not send it)`)
)

const maxSIP = 65535

var (
	sipIn    = make(chan *Msg, 32)
	tcp      net.Conn              // current TCP connection, nil = not connected
	tcpLost  = make(chan net.Conn) // a reader reports a closed connection
	udpLost  = make(chan udpConn)
	tcpAlive time.Time // next keep-alive
)

func viaProto() string {
	if *useTCP {
		return "SIP/2.0/TCP "
	}
	return "SIP/2.0/UDP "
}

func contactHeader() string {
	h := "Contact: <sip:" + *user + "@" + contactAddr
	if *useTCP {
		h += ";transport=tcp"
	}
	return h + ">"
}

// connect opens the SIP socket or connection if needed. It must run before a
// message is built, because Via and Contact carry our address.
func connect() error {
	if !*useTCP {
		if conn != nil {
			return nil
		}
		return openUDP()
	}
	if tcp != nil {
		return nil
	}
	server := net.JoinHostPort(srvAddr.IP.String(), strconv.Itoa(srvAddr.Port))
	var c net.Conn
	var public *net.UDPAddr
	var err error
	if socks.addr != "" {
		c, public, err = socksDial(server)
	} else {
		d := net.Dialer{Timeout: 3 * time.Second}
		if bindIP != nil || *port != 0 {
			d.LocalAddr = &net.TCPAddr{IP: bindIP, Port: *port}
		}
		c, err = d.Dial("tcp4", server)
	}
	if err != nil {
		return err
	}
	tcp, contactAddr, tcpAlive = c, c.LocalAddr().String(), time.Now().Add(30*time.Second)
	if public != nil && public.IP != nil && !public.IP.IsUnspecified() {
		contactAddr = public.String()
	}
	log.Print("TCP connected to ", server)
	go readTCP(c)
	return nil
}

func openUDP() error {
	var c udpConn
	var a *net.UDPAddr
	if socks.addr != "" {
		s, err := socksAssociate()
		if err != nil {
			return err
		}
		c, a = s, s.relay
	} else {
		u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: bindIP, Port: *port})
		if err != nil {
			return err
		}
		c, a = u, &net.UDPAddr{IP: localIP(), Port: u.LocalAddr().(*net.UDPAddr).Port}
	}
	contactAddr = a.String()
	if *stunSrv != "" { // through the proxy this gives the proxy's public address
		if p, err := stun(c, *stunSrv); err == nil {
			contactAddr = p.String()
			log.Print("STUN: public SIP address ", contactAddr)
		} else {
			log.Print(err)
		}
	}
	conn = c
	go readUDP(c)
	return nil
}

func readUDP(c udpConn) {
	buf := make([]byte, maxSIP)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			udpLost <- c
			return
		}
		if !from.IP.Equal(srvAddr.IP) { // accept SIP only from our server
			continue
		}
		if m, ok := parse(buf[:n]); ok {
			sipIn <- m
		}
	}
}

// dropUDP handles a lost socket (the proxy closed the association).
func dropUDP(c udpConn) {
	if c != conn {
		return
	}
	c.Close()
	conn = nil
	log.Print("SIP UDP socket closed")
	if *reg {
		registered = false
		regNext = time.Now().Add(*retryDelay)
	}
}

func readTCP(c net.Conn) {
	r := bufio.NewReader(c)
	for {
		b, err := readSIP(r)
		if err != nil {
			break
		}
		if m, ok := parse(b); ok {
			sipIn <- m
		}
	}
	c.Close()
	tcpLost <- c
}

// readSIP cuts one message out of the stream using Content-Length.
func readSIP(r *bufio.Reader) ([]byte, error) {
	var msg []byte
	length := 0
	for {
		line, err := r.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		if len(msg) == 0 && len(strings.TrimSpace(string(line))) == 0 {
			continue // keep-alive between messages
		}
		msg = append(msg, line...)
		if len(msg) > maxSIP {
			return nil, errors.New("SIP message is too long")
		}
		s := strings.TrimRight(string(line), "\r\n")
		if s == "" {
			break
		}
		if k, v, ok := strings.Cut(s, ":"); ok {
			k = strings.ToLower(strings.TrimSpace(k))
			if k == "content-length" || k == "l" {
				length, err = strconv.Atoi(strings.TrimSpace(v))
				if err != nil || length < 0 || length > maxSIP {
					return nil, errors.New("invalid Content-Length")
				}
			}
		}
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append(msg, body...), nil
}

func send(b []byte) {
	if err := connect(); err != nil {
		log.Print("send: ", err)
		return
	}
	if !*useTCP {
		if _, err := conn.WriteToUDP(b, srvAddr); err != nil {
			log.Print("send: ", err)
		}
		return
	}
	tcp.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if _, err := tcp.Write(b); err != nil {
		log.Print("send: ", err)
		tcp.Close() // the reader reports the loss
	}
}

// dropTCP handles a closed connection: register again over a new one.
func dropTCP(c net.Conn) {
	if c != tcp {
		return
	}
	tcp = nil
	log.Print("TCP connection closed")
	if *reg {
		registered = false
		regNext = time.Now().Add(*retryDelay)
	}
}

func keepAlive(now time.Time) {
	if tcp != nil && now.After(tcpAlive) {
		tcpAlive = now.Add(30 * time.Second)
		send([]byte("\r\n\r\n"))
	}
}
