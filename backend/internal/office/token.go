// Package office is what the Office module needs from the platform: signed
// tokens shared with ONLYOFFICE, and a record of which version of a file each
// open editor started from.
package office

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var errBadToken = errors.New("bad token")

var b64 = base64.RawURLEncoding

// header is the only one accepted, so "alg": "none" and friends never are.
var header = b64.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

func signature(secret []byte, signed string) string {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(signed))
	return b64.EncodeToString(m.Sum(nil))
}

// Sign makes an HS256 JWT, the form ONLYOFFICE expects.
func Sign(secret []byte, claims any) (string, error) {
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signed := header + "." + b64.EncodeToString(body)
	return signed + "." + signature(secret, signed), nil
}

// Verify checks an HS256 JWT and its "exp", and decodes the claims into out.
func Verify(secret []byte, token string, out any) error {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return errBadToken
	}
	var h struct {
		Alg string `json:"alg"`
	}
	raw, err := b64.DecodeString(parts[0])
	if err != nil || json.Unmarshal(raw, &h) != nil || h.Alg != "HS256" {
		return errBadToken
	}
	if !hmac.Equal([]byte(parts[2]), []byte(signature(secret, parts[0]+"."+parts[1]))) {
		return errBadToken
	}
	body, err := b64.DecodeString(parts[1])
	if err != nil {
		return errBadToken
	}
	var times struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(body, &times) != nil || (times.Exp != 0 && time.Now().Unix() > times.Exp) {
		return errBadToken
	}
	return json.Unmarshal(body, out)
}
