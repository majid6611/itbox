package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"golang.org/x/crypto/ssh"
)

// rcloneKey is the fixed key rclone itself uses to "obscure" a password in
// its settings. It is not protection (anyone can reverse it); rclone simply
// refuses a plain password there. The real copy of the password is in the
// database, like the AWS secret.
var rcloneKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

func obscureRclonePassword(plain string) (string, error) {
	block, err := aes.NewCipher(rcloneKey)
	if err != nil {
		return "", err
	}
	buf := make([]byte, aes.BlockSize+len(plain))
	iv := buf[:aes.BlockSize]
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	cipher.NewCTR(block, iv).XORKeyStream(buf[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// fetchSFTPHostKey connects just far enough to learn the server's host key.
func fetchSFTPHostKey(ctx context.Context, host string, port int) (ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	var key ssh.PublicKey
	cfg := &ssh.ClientConfig{
		User: "itbox",
		// Stop here, before any login: a server counts a failed login against
		// us and soon refuses to talk to this address for a while.
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			key = k
			return errors.New("got the host key")
		},
		Timeout: 10 * time.Second,
	}
	c, _, _, err := ssh.NewClientConn(conn, addr, cfg)
	if c != nil {
		_ = c.Close()
	}
	if key == nil {
		if err == nil {
			err = fmt.Errorf("no host key offered")
		}
		return nil, err
	}
	return key, nil
}

func hostKeyLine(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

func fingerprintOf(line string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// checkSFTPFields rejects what can't be a working SFTP destination. It
// returns the cleaned folder.
func checkSFTPFields(c *BackupConfig) (string, error) {
	c.SFTPHost = strings.TrimSpace(c.SFTPHost)
	c.SFTPUser = strings.TrimSpace(c.SFTPUser)
	folder := strings.TrimRight(strings.TrimSpace(c.SFTPPath), "/")
	switch {
	case c.SFTPHost == "" || strings.ContainsAny(c.SFTPHost, " /\\@") || strings.Contains(c.SFTPHost, "://"):
		return "", huma.Error400BadRequest("enter the server's address, like nas.office.local")
	case c.SFTPPort < 1 || c.SFTPPort > 65535:
		return "", huma.Error400BadRequest("the port must be a number from 1 to 65535 (SFTP is usually 22)")
	case c.SFTPUser == "":
		return "", huma.Error400BadRequest("enter the SFTP user name")
	case c.SFTPPassword == "":
		return "", huma.Error400BadRequest("enter the SFTP password")
	case folder == "" || strings.Contains(folder, "..") || strings.ContainsAny(folder, "\r\n"):
		return "", huma.Error400BadRequest("enter the folder to keep backups in, like /backups/itbox")
	}
	return folder, nil
}

// sftpRemote builds the rclone settings for the saved SFTP destination, after
// checking the server is still the one whose key was saved.
func (s *Server) sftpRemote(ctx context.Context, cfg BackupConfig) (map[string]string, string, error) {
	if cfg.SFTPHost == "" || cfg.SFTPUser == "" || cfg.SFTPPassword == "" || cfg.SFTPPath == "" || cfg.SFTPHostKey == "" {
		return nil, "", fmt.Errorf("SFTP backup isn't fully configured yet — fill in the server, user, password and folder in Settings")
	}
	key, err := fetchSFTPHostKey(ctx, cfg.SFTPHost, cfg.SFTPPort)
	if err != nil {
		return nil, "", fmt.Errorf("can't reach the SFTP server %s:%d — is it on and is the address right? (%v)", cfg.SFTPHost, cfg.SFTPPort, err)
	}
	if !bytes.Equal(key.Marshal(), mustHostKeyBytes(cfg.SFTPHostKey)) {
		return nil, "", fmt.Errorf("the SFTP server's identity changed since you saved it, so nothing was sent. If you replaced or reinstalled that server, open Backup settings and press Save to trust it again")
	}
	pass, err := obscureRclonePassword(cfg.SFTPPassword)
	if err != nil {
		return nil, "", err
	}
	env := map[string]string{
		"RCLONE_CONFIG_BACKUP_TYPE": "sftp",
		"RCLONE_CONFIG_BACKUP_HOST": cfg.SFTPHost,
		"RCLONE_CONFIG_BACKUP_PORT": strconv.Itoa(cfg.SFTPPort),
		"RCLONE_CONFIG_BACKUP_USER": cfg.SFTPUser,
		"RCLONE_CONFIG_BACKUP_PASS": pass,
		// rclone itself refuses any other server for the whole transfer, so
		// nothing can be swapped in after the check above.
		"RCLONE_CONFIG_BACKUP_HOST_KEYS": cfg.SFTPHostKey,
	}
	return env, "backup:" + cfg.SFTPPath, nil
}

func mustHostKeyBytes(line string) []byte {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return nil
	}
	return k.Marshal()
}
