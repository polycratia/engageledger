package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polycratia/engageledger/billable"
	"github.com/polycratia/engageledger/journal"
)

func TestBillDerivesTheExampleJournal(t *testing.T) {
	path := billSeed(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"bill", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("bill exited %d, want 0: %s", code, stderr.String())
	}
	want := `{"currency":"EUR","events":[{"amount":100000,"currency":"EUR","kind":"milestone","milestone":"m1"}],"total":100000}` + "\n"
	if got := stdout.String(); got != want {
		t.Fatalf("bill wrote\n%s\nwant\n%s", got, want)
	}
}

func TestBillRefusesAManualLineWithoutAnEffectiveChangeOrder(t *testing.T) {
	path := billSeed(t)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the example journal: %v", err)
	}
	events, err := journal.Replay(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("replaying the example journal: %v", err)
	}
	body, err := billable.ManualBody(5000, "extra workshop day", strings.Repeat("0", 64))
	if err != nil {
		t.Fatalf("ManualBody: %v", err)
	}
	var tail bytes.Buffer
	if _, err := journal.Resume(&tail, events[len(events)-1]).Append(billable.EventManual, body); err != nil {
		t.Fatalf("appending the manual line: %v", err)
	}
	if err := os.WriteFile(path, append(data, tail.Bytes()...), 0o644); err != nil {
		t.Fatalf("writing the journal: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{"bill", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("bill exited %d, want 1: %s", code, stderr.String())
	}
	if stdout.Len() > 0 {
		t.Fatalf("a refused journal still wrote %q", stdout.String())
	}
	want := "line " + itoaLine(len(events)+1)
	if got := stderr.String(); !strings.Contains(got, want) {
		t.Fatalf("bill reported %q, want it to name %s", got, want)
	}
}

func billSeed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "engagement.jsonl")
	if err := seed(path); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return path
}

func itoaLine(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoaLine(n/10) + string(rune('0'+n%10))
}
