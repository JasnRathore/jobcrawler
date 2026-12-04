package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestColorizerWrapsOnlyWhenEnabled(t *testing.T) {
	enabled := colorizer{enabled: true}
	if got, want := enabled.green("ok"), ansiGreen+"ok"+ansiReset; got != want {
		t.Fatalf("green = %q, want %q", got, want)
	}
	disabled := colorizer{enabled: false}
	if got := disabled.green("ok"); got != "ok" {
		t.Fatalf("disabled green = %q, want plain text", got)
	}
}

func TestColorsDisabledForNonTerminalWriter(t *testing.T) {
	if colorsEnabled(&bytes.Buffer{}) {
		t.Fatal("colors enabled for a buffer; redirected output must stay plain")
	}
}

func TestColorLogWriterColorsKnownLines(t *testing.T) {
	var buf bytes.Buffer
	writer := colorLogWriter{out: &buf, enabled: true}
	if _, err := writer.Write([]byte("company board is gone\n")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), ansiGreen) {
		t.Fatalf("gone line not colored: %q", buf.String())
	}

	buf.Reset()
	if _, err := writer.Write([]byte("plain line\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Fatalf("plain line unexpectedly colored: %q", buf.String())
	}
}