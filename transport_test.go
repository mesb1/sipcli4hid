package main

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadSIP(t *testing.T) {
	a := "SIP/2.0 200 OK\r\nl: 4\r\n\r\nbody"
	b := "BYE sip:a SIP/2.0\r\nContent-Length: 0\r\n\r\n"
	r := bufio.NewReader(strings.NewReader("\r\n\r\n" + a + "\r\n" + b))
	for _, want := range []string{a, b} {
		got, err := readSIP(r)
		if err != nil || string(got) != want {
			t.Fatalf("%q %v", got, err)
		}
	}
	bad := bufio.NewReader(strings.NewReader("X\r\nContent-Length: -1\r\n\r\n"))
	if _, err := readSIP(bad); err == nil {
		t.Fatal("expected an error")
	}
}
