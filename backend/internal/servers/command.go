package servers

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
)

// Script is what a new worker runs.
//
//go:embed join.sh
var Script []byte

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Command is the one line an admin runs on the new machine. It checks the
// script against its fingerprint before running it, so the download needs no
// trust, also with the server's own HTTPS certificate (-k).
func Command(baseURL, token string, id int, mainAddress string, keys Keys) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", invalid("bad address for this panel")
	}
	base := u.Scheme + "://" + u.Host
	sum := sha256.Sum256(Script)
	return fmt.Sprintf("curl -fsSk %s -o itbox-join.sh && echo '%s  itbox-join.sh' | sha256sum -c && sudo sh itbox-join.sh %s %s %s %s %s %s",
		quote(base+"/api/join/script"), hex.EncodeToString(sum[:]),
		quote(base), quote(token), linkIP(id), quote(mainAddress), quote(keys.Link), quote(keys.SSH)), nil
}
