package link

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
)

func startup(params ...string) []byte {
	body := []byte(strings.Join(params, "\x00") + "\x00\x00")
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)+8))
	out = binary.BigEndian.AppendUint32(out, 196608)
	return append(out, body...)
}

func TestGateAdmitsOnlyTheWorkersOwnLogins(t *testing.T) {
	database, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	go func() {
		for {
			c, err := database.Accept()
			if err != nil {
				return
			}
			go func() { c.Read(make([]byte, 512)); c.Write([]byte("REACHED")); c.Close() }()
		}
	}()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go Serve(ctx, l, database.Addr().String(), func(ip string) []string { return []string{"itm_voip"} })

	ssl := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 8), sslRequest)
	for name, c := range map[string]struct {
		send    []byte
		reached bool
	}{
		"its own login":          {startup("user", "itm_voip", "database", "x"), true},
		"after asking for TLS":   {append(append([]byte{}, ssl...), startup("user", "itm_voip")...), true},
		"the platform's login":   {startup("user", "itplatform", "database", "x"), false},
		"another module's login": {startup("user", "itm_wiki"), false},
		"two user names":         {startup("user", "itm_voip", "user", "itplatform"), false},
		"no user name":           {startup("database", "x"), false},
		"not a database client":  {[]byte("GET / HTTP/1.1\r\n\r\n"), false},
	} {
		conn, err := net.Dial("tcp", l.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		conn.Write(c.send)
		reply, _ := io.ReadAll(conn)
		conn.Close()
		if got := strings.Contains(string(reply), "REACHED"); got != c.reached {
			t.Errorf("%s: reached the database = %v, reply %q", name, got, reply)
		}
	}
}

func TestConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if c, err := Read(dir); err != nil || len(c.Peers) != 0 {
		t.Fatal(c, err)
	}
	want := Config{PrivateKey: "k", Peers: []Peer{{PublicKey: "p", Endpoint: "10.0.0.9", IP: "10.77.0.2", Logins: []string{"itm_voip"}}}}
	if err := Write(dir, want); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(dir); err != nil || got.Peers[0].IP != "10.77.0.2" {
		t.Fatal(got, err)
	}
}
