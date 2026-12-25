package office

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

type claims struct {
	K   string `json:"k"`
	Exp int64  `json:"exp,omitempty"`
}

func TestSignAndVerify(t *testing.T) {
	secret := []byte("s3cret")
	tok, err := Sign(secret, claims{K: "abc", Exp: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	var got claims
	if err := Verify(secret, tok, &got); err != nil || got.K != "abc" {
		t.Fatalf("verify = %+v, %v", got, err)
	}
}

func TestVerifyRejects(t *testing.T) {
	secret := []byte("s3cret")
	good, _ := Sign(secret, claims{K: "abc"})
	expired, _ := Sign(secret, claims{K: "abc", Exp: time.Now().Add(-time.Minute).Unix()})
	parts := strings.Split(good, ".")
	enc := base64.RawURLEncoding.EncodeToString
	none := enc([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + parts[1] + "."
	altered := parts[0] + "." + enc([]byte(`{"k":"other"}`)) + "." + parts[2]
	wrongKey, _ := Sign([]byte("other"), claims{K: "abc"})
	for name, tok := range map[string]string{"expired": expired, "alg none": none, "altered": altered, "wrong key": wrongKey, "empty": "", "junk": "a.b.c"} {
		var got claims
		if err := Verify(secret, tok, &got); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
