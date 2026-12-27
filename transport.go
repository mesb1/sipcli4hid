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
	tcpAlive time.Time             // next keep-alive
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

// connect opens the TCP connection if needed. It must run before a message is
// built, because Via and Contact carry the local address of the connection.
func connect() error {
	if !*useTCP || tcp != nil {
		return nil
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	if bindIP != nil || *port != 0 {
		d.LocalAddr = &net.TCPAddr{IP: bindIP, Port: *port}
	}
	c, err := d.Dial("tcp4", net.JoinHostPort(srvAddr.IP.String(), strconv.Itoa(srvAddr.Port)))
	if err != nil {
		return err
	}
	tcp, contactAddr, tcpAlive = c, c.LocalAddr().String(), time.Now().Add(30*time.Second)
	log.Print("TCP connected to ", c.RemoteAddr())
	go readTCP(c)
	return nil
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
	if !*useTCP {
		if _, err := conn.WriteToUDP(b, srvAddr); err != nil {
			log.Print("send: ", err)
		}
		return
	}
	if err := connect(); err != nil {
		log.Print("send: ", err)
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
