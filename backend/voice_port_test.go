package main

import (
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestVoiceOnTheAppPort(t *testing.T) {
	voice, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer voice.Close()
	go func() {
		for {
			c, err := voice.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }() // echo
		}
	}()
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := newVoicePortListener(raw, voice.Addr().String())
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") })}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	addr := raw.Addr().String()

	silent, _ := net.Dial("tcp", addr) // says nothing: mustn't hold anyone up
	defer silent.Close()

	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	pkt := []byte{0, 3, 'a', 'b', 'c'}
	c.Write(pkt)
	got := make([]byte, len(pkt))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != string(pkt) {
		t.Fatalf("voice: %q %v", got, err)
	}
	c.Close()

	res, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "page" {
		t.Fatalf("page: %q", b)
	}
	srv.Close()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("didn't stop")
	}
}
