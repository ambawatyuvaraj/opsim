package infra

import (
	"strings"
	"testing"
)

func TestKindConfigNodeCount(t *testing.T) {
	one := kindConfig(1)
	if strings.Count(one, "role: control-plane") != 1 || strings.Contains(one, "role: worker") {
		t.Errorf("kindConfig(1):\n%s", one)
	}
	three := kindConfig(3)
	if strings.Count(three, "role: worker") != 2 {
		t.Errorf("kindConfig(3) workers != 2:\n%s", three)
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("/a b/c'd"); got != `'/a b/c'\''d'` {
		t.Errorf("shellQuote = %s", got)
	}
}

func TestDemuxDockerStream(t *testing.T) {
	// stdout frame "hi" + stderr frame "err"
	stream := append([]byte{1, 0, 0, 0, 0, 0, 0, 2}, []byte("hi")...)
	stream = append(stream, append([]byte{2, 0, 0, 0, 0, 0, 0, 3}, []byte("err")...)...)
	var out, errb strings.Builder
	if err := demuxDockerStream(strings.NewReader(string(stream)), &out, &errb); err != nil {
		t.Fatal(err)
	}
	if out.String() != "hi" || errb.String() != "err" {
		t.Errorf("out=%q err=%q", out.String(), errb.String())
	}
}

func TestRedact(t *testing.T) {
	if got := redact("push http://u:tok123@host", "tok123"); strings.Contains(got, "tok123") {
		t.Errorf("token leaked: %s", got)
	}
}
