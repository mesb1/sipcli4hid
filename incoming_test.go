package main

import (
	"os"
	"testing"
)

func TestRules(t *testing.T) {
	path := t.TempDir() + "/list"
	os.WriteFile(path, []byte("// spam\n+7 (900) 111-22-33\n102=/tmp/a b,c.wav\n"), 0o600)
	r, err := parseRules("@" + path)
	if err != nil || len(r) != 2 || r["102"] != "/tmp/a b,c.wav" {
		t.Fatal(r, err)
	}
	if _, ok := r["+79001112233"]; !ok {
		t.Fatal(r)
	}
	if _, err := parseRules("=x"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestChoices(t *testing.T) {
	defer func() { *ringOn, *ringFile, *onCall, ringRules, runRules = false, "", "", nil, nil }()
	ringRules = map[string]string{"101": "", "102": "vip.wav"}
	if _, ok := ringChoice("103"); ok {
		t.Fatal("only listed numbers must ring")
	}
	*ringFile = "def.wav"
	if f, ok := ringChoice("101"); !ok || f != "def.wav" {
		t.Fatal(f)
	}
	if _, ok := ringChoice("103"); ok {
		t.Fatal("-ring-file must not widen -ring-for")
	}
	*ringOn = true
	if f, ok := ringChoice("103"); !ok || f != "def.wav" {
		t.Fatal(f)
	}
	if f, _ := ringChoice("102"); f != "vip.wav" {
		t.Fatal(f)
	}
	*onCall, runRules = "all.sh", map[string]string{"101": "one.sh"}
	if programFor("101") != "one.sh" || programFor("103") != "all.sh" {
		t.Fatal("program choice")
	}
}
