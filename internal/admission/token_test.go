package admission_test

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/zaheercena/surgefront/internal/admission"
)

func TestTokenSignsAndRotates(t *testing.T) {
	first := key("one")
	second := key("two")
	keys, err := admission.ParseKeys(first + "," + second)
	if err != nil {
		t.Fatal(err)
	}
	token, err := keys.Sign(admission.Claims{
		Session:  "session-00000001",
		Queue:    "gate",
		Host:     "shop.example.com",
		Route:    "/checkout",
		Match:    "prefix",
		Campaign: "launch",
	}, time.Now(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := keys.Verify(token, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if claims.Campaign != "launch" || claims.Host != "shop.example.com" || claims.Queue != "gate" {
		t.Fatalf("claims = %+v", claims)
	}
	onlySecond, err := admission.ParseKeys(second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := onlySecond.Verify(token, time.Now()); !errors.Is(err, admission.ErrToken) {
		t.Fatalf("old key err = %v", err)
	}
	parts := strings.Split(token, ".")
	parts[1] = parts[1][:len(parts[1])-2] + "aa"
	if _, err := keys.Verify(strings.Join(parts, "."), time.Now()); !errors.Is(err, admission.ErrToken) {
		t.Fatal("tampered token was accepted")
	}
	if _, err := keys.Verify(token, time.Now().Add(2*time.Hour)); !errors.Is(err, admission.ErrToken) {
		t.Fatal("expired token was accepted")
	}
}

func TestParseKeys(t *testing.T) {
	if _, err := admission.ParseKeys("short:" + base64.StdEncoding.EncodeToString([]byte("tiny"))); err == nil {
		t.Fatal("expected a short key to fail")
	}
	if _, err := admission.ParseKeys("one:" + secret() + ",one:" + secret()); err == nil {
		t.Fatal("expected a repeated key id to fail")
	}
}

func key(id string) string {
	return id + ":" + secret()
}

func secret() string {
	return base64.StdEncoding.EncodeToString(make([]byte, 32))
}
