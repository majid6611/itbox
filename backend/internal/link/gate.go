package link

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"slices"
	"time"
)

const (
	sslRequest    = 80877103
	gssRequest    = 80877104
	cancelRequest = 80877102
)

// readStartup reads a PostgreSQL client's opening message, answering "no" to
// requests to encrypt (the link is already encrypted). It returns the message
// to pass on and the login it asks for ("" for a cancel request).
func readStartup(client io.ReadWriter) (message []byte, user string, err error) {
	for range 3 {
		head := make([]byte, 8)
		if _, err := io.ReadFull(client, head); err != nil {
			return nil, "", err
		}
		size, code := binary.BigEndian.Uint32(head), binary.BigEndian.Uint32(head[4:])
		if size < 8 || size > 10000 {
			return nil, "", errors.New("not a database client")
		}
		body := make([]byte, size-8)
		if _, err := io.ReadFull(client, body); err != nil {
			return nil, "", err
		}
		message = append(head, body...)
		switch {
		case code == sslRequest || code == gssRequest:
			if _, err := client.Write([]byte{'N'}); err != nil {
				return nil, "", err
			}
		case code == cancelRequest:
			return message, "", nil
		case code>>16 == 3:
			fields := bytes.Split(body, []byte{0})
			users := 0
			for i := 0; i+1 < len(fields) && len(fields[i]) > 0; i += 2 {
				if string(fields[i]) == "user" {
					user, users = string(fields[i+1]), users+1
				}
			}
			// Exactly one: a second would win on the server and get past us.
			if users != 1 || user == "" {
				return nil, "", errors.New("no single user name")
			}
			return message, user, nil
		default:
			return nil, "", fmt.Errorf("unknown request %d", code)
		}
	}
	return nil, "", errors.New("too many requests to encrypt")
}

// refusal is a PostgreSQL error message.
func refusal(text string) []byte {
	body := []byte("SFATAL\x00C28000\x00M" + text + "\x00\x00")
	out := binary.BigEndian.AppendUint32([]byte{'E'}, uint32(len(body)+4))
	return append(out, body...)
}

// Serve passes database connections from workers on to the database, letting
// each worker sign in only as the modules placed on it.
func Serve(ctx context.Context, l net.Listener, database string, logins func(ip string) []string) error {
	go func() { <-ctx.Done(); l.Close() }()
	for {
		client, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer client.Close()
			ip, _, _ := net.SplitHostPort(client.RemoteAddr().String())
			_ = client.SetDeadline(time.Now().Add(10 * time.Second))
			message, user, err := readStartup(client)
			if err != nil {
				return
			}
			if user != "" && !slices.Contains(logins(ip), user) {
				log.Printf("link: refused %s signing in as %q", ip, user)
				_, _ = client.Write(refusal("this server may not use that database login"))
				return
			}
			_ = client.SetDeadline(time.Time{})
			db, err := net.DialTimeout("tcp", database, 5*time.Second)
			if err != nil {
				log.Printf("link: database: %v", err)
				return
			}
			defer db.Close()
			if _, err := db.Write(message); err != nil {
				return
			}
			go func() { _, _ = io.Copy(db, client); db.Close() }()
			_, _ = io.Copy(client, db)
		}()
	}
}
