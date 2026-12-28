package link

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
)

func command(stdin string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}

// apply makes the WireGuard interface match the config.
func apply(dir string, c Config) error {
	if _, err := net.InterfaceByName(Interface); err != nil {
		if err := command("", "ip", "link", "add", Interface, "type", "wireguard"); err != nil {
			return err
		}
	}
	var conf strings.Builder
	fmt.Fprintf(&conf, "[Interface]\nPrivateKey = %s\nListenPort = %d\n", c.PrivateKey, Port)
	for _, p := range c.Peers {
		fmt.Fprintf(&conf, "[Peer]\nPublicKey = %s\nAllowedIPs = %s/32\nEndpoint = %s\nPersistentKeepalive = 25\n",
			p.PublicKey, p.IP, net.JoinHostPort(p.Endpoint, strconv.Itoa(Port)))
	}
	file := filepath.Join(dir, "wg.conf")
	if err := os.WriteFile(file, []byte(conf.String()), 0o600); err != nil {
		return err
	}
	if err := command("", "wg", "syncconf", Interface, file); err != nil {
		return err
	}
	if err := command("", "ip", "address", "replace", MainIP+"/24", "dev", Interface); err != nil {
		return err
	}
	return command("", "ip", "link", "set", Interface, "up")
}

// Run keeps the link matching the platform's config until ctx ends. With no
// workers it does nothing at all.
func Run(ctx context.Context, dir string) error {
	var (
		mu      sync.RWMutex
		current Config
		applied Config
		gate    net.Listener
		last    string
	)
	logins := func(ip string) []string {
		mu.RLock()
		defer mu.RUnlock()
		for _, p := range current.Peers {
			if p.IP == ip {
				return p.Logins
			}
		}
		return nil
	}
	report := func(err error) { // once per new problem, not every few seconds
		if text := err.Error(); text != last {
			log.Printf("link: %s", text)
			last = text
		}
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		c, err := Read(dir)
		switch {
		case err != nil:
			report(err)
		case len(c.Peers) == 0:
			mu.Lock()
			current = c
			mu.Unlock()
			if _, err := net.InterfaceByName(Interface); err == nil {
				if err := command("", "ip", "link", "delete", Interface); err != nil {
					report(err)
				}
			}
			if gate != nil {
				gate.Close()
				gate = nil
			}
			applied = Config{}
		default:
			mu.Lock()
			current = c
			mu.Unlock()
			_, missing := net.InterfaceByName(Interface)
			if missing != nil || !reflect.DeepEqual(c, applied) {
				if err := apply(dir, c); err != nil {
					report(err)
					break
				}
				applied, last = c, ""
				log.Printf("link: %d server(s) connected", len(c.Peers))
			}
			if gate == nil {
				l, err := net.Listen("tcp", net.JoinHostPort(MainIP, strconv.Itoa(DBPort)))
				if err != nil {
					report(err)
					break
				}
				gate = l
				go func() { _ = Serve(ctx, l, LocalDB, logins) }()
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
