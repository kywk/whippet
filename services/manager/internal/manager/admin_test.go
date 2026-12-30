package manager

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"golang.org/x/net/websocket"
)

func TestAdminCapabilitiesFailClosed(t *testing.T) {
	valid := `{"version":1,"engines":["builtin","pi"],"skills":["test-author"]}`
	caps := parseAdminCapabilities(valid, "revision")
	if caps == nil || caps.WorkerRevision != "revision" || len(caps.Engines) != 2 {
		t.Fatalf("%+v", caps)
	}
	for name, label := range map[string]string{
		"missing label":    "",
		"other version":    strings.Replace(valid, `"version":1`, `"version":2`, 1),
		"unknown engine":   strings.Replace(valid, `"pi"`, `"shell"`, 1),
		"duplicate engine": strings.Replace(valid, `"pi"`, `"builtin"`, 1),
		"no skills":        strings.Replace(valid, `"test-author"`, ``, 1),
		"extra field":      strings.Replace(valid, `{`, `{"admin":true,`, 1),
		"duplicate field":  strings.Replace(valid, `{`, `{"version":1,`, 1),
		"oversized":        valid + strings.Repeat(" ", 2048),
	} {
		if parseAdminCapabilities(label, "revision") != nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAdminAckBindsOneNonceToTheLiveConnection(t *testing.T) {
	nonce := strings.Repeat("a", 32)
	ack := func(value string) json.RawMessage {
		return json.RawMessage(`{"admin":{"connectionNonce":"` + value + `"}}`)
	}
	conn := new(websocket.Conn)
	m := &Manager{conn: conn}
	if err := m.acceptAdminAck(context.Background(), conn, ack("ignored")); err != nil || m.currentKeySession() != nil {
		t.Fatal("a Manager without admin capabilities opened a key session", err)
	}
	m.admin = &adminCapabilities{}
	ctx, cancel := context.WithCancel(context.Background())
	for name, raw := range map[string]json.RawMessage{
		"short nonce":  ack("abc"),
		"extra field":  json.RawMessage(`{"admin":{"connectionNonce":"` + nonce + `","x":1}}`),
		"extra parent": json.RawMessage(`{"x":1,"admin":{"connectionNonce":"` + nonce + `"}}`),
		"missing":      json.RawMessage(`{}`),
	} {
		if m.acceptAdminAck(ctx, conn, raw) == nil || m.currentKeySession() != nil {
			t.Errorf("%s accepted", name)
		}
	}
	if m.acceptAdminAck(ctx, new(websocket.Conn), ack(nonce)) == nil || m.currentKeySession() != nil {
		t.Fatal("a replaced connection opened a key session")
	}
	for range 2 {
		if err := m.acceptAdminAck(ctx, conn, ack(nonce)); err != nil {
			t.Fatal(err)
		}
	}
	if s := m.currentKeySession(); s == nil || s.nonce != nonce {
		t.Fatal("key session missing")
	}
	if m.acceptAdminAck(ctx, conn, ack(strings.Repeat("b", 32))) == nil {
		t.Fatal("nonce changed within one connection")
	}
	cancel()
	if m.currentKeySession() != nil {
		t.Fatal("key session outlived its connection")
	}
}
