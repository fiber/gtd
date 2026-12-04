package web

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fiber/gtd/store"
)

// TestPushSeal: the example of RFC 8291, appendix A. The same keys and salt
// must give the same bytes: a browser reads nothing else.
func TestPushSeal(t *testing.T) {
	dec := func(s string) []byte {
		b, err := b64.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	own, err := ecdh.P256().NewPrivateKey(dec("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := pushSeal([]byte("When I grow up, I want to be a watermelon"),
		dec("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		dec("BTBZMqHH6r4Tts7J_aSIgg"), own, dec("DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Errorf("sealed:\n  %s\nwant:\n  %s", b64.EncodeToString(got), want)
	}
}

// device is a browser as the push service and the server see it: it has a
// key pair and a secret, and opens what was sealed for it.
type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) device {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return device{key, auth}
}

func (d device) open(t *testing.T, sealed []byte) []byte {
	t.Helper()
	salt, n := sealed[:16], int(sealed[20])
	if binary.BigEndian.Uint32(sealed[16:20]) != 4096 || n != 65 {
		t.Fatalf("header: record %d, key of %d bytes", binary.BigEndian.Uint32(sealed[16:20]), n)
	}
	sender, err := ecdh.P256().NewPublicKey(sealed[21 : 21+n])
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := d.key.ECDH(sender)
	prk, _ := hkdf.Extract(sha256.New, secret, d.auth)
	ikm, _ := hkdf.Expand(sha256.New, prk, "WebPush: info\x00"+string(d.key.PublicKey().Bytes())+string(sender.Bytes()), 32)
	prk, _ = hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed[21+n:], nil)
	if err != nil || plain[len(plain)-1] != 2 {
		t.Fatalf("the device cannot read it: %v", err)
	}
	return plain[:len(plain)-1]
}

// TestPush: a device is set up, and what "From others" gets goes there too:
// encrypted for that device, signed by the server, worded for a lock
// screen. A device the push service has forgotten is dropped.
func TestPush(t *testing.T) {
	s := newSite(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	s.srv.PushKey, s.srv.PushContact, s.srv.pushAnyHost = key, "https://gtd.example.org", true
	dev := newDevice(t)
	var mu sync.Mutex
	var got []pushMsg
	var auths []string
	gone := false
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if gone {
			w.WriteHeader(http.StatusGone)
			return
		}
		sealed, _ := io.ReadAll(r.Body)
		var m pushMsg
		if err := json.Unmarshal(dev.open(t, sealed), &m); err != nil || r.Header.Get("Content-Encoding") != "aes128gcm" || r.Header.Get("TTL") == "" {
			t.Errorf("the push: %v, %v", err, r.Header)
		}
		got, auths = append(got, m), append(auths, r.Header.Get("Authorization"))
		w.WriteHeader(http.StatusCreated)
	}))
	defer svc.Close()
	wait := func(n int) []pushMsg {
		t.Helper()
		for range 200 {
			mu.Lock()
			if len(got) >= n {
				defer mu.Unlock()
				return got
			}
			mu.Unlock()
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%d notices arrived, want %d", len(got), n)
		return nil
	}

	robin := s.login("robin")
	var st struct {
		Key     string
		Devices int
	}
	robin.ok("GET", "/api/v1/push", nil, &st)
	if pub, _ := key.PublicKey.ECDH(); st.Key != b64.EncodeToString(pub.Bytes()) || st.Devices != 0 {
		t.Fatalf("status: %+v", st)
	}
	sub := map[string]any{"endpoint": svc.URL + "/send/abc", "expirationTime": nil,
		"keys": map[string]string{"p256dh": b64.EncodeToString(dev.key.PublicKey().Bytes()), "auth": b64.EncodeToString(dev.auth)}}
	// Only a browser maker's push service is an address gtd posts to.
	if code, _ := robin.do("POST", "/api/v1/push", sub, nil); code != http.StatusBadRequest {
		t.Errorf("an endpoint on any host: %d", code)
	}
	if pushHost(svc.URL) || !pushHost("https://fcm.googleapis.com/fcm/send/x") || !pushHost("https://web.push.apple.com/Q") ||
		pushHost("https://evil.example/fcm.googleapis.com") || pushHost("https://fcm.googleapis.com.evil.example/") || pushHost("http://fcm.googleapis.com/x") {
		t.Error("which hosts are push services")
	}
	// The stand-in speaks plain HTTP: stored directly, as the handler would.
	s.st.PutUserState("robin", pushState, []pushSub{{Endpoint: svc.URL + "/send/abc", P256dh: b64.EncodeToString(dev.key.PublicKey().Bytes()), Auth: b64.EncodeToString(dev.auth)}})

	var res struct{ Sent, Failed int }
	robin.ok("POST", "/api/v1/push/test", nil, &res)
	if m := wait(1); res.Sent != 1 || res.Failed != 0 || m[0].Tag != "test" || m[0].Title == "" {
		t.Fatalf("the test notice: %+v %+v", res, m)
	}
	// The token names the push service and is signed by the server's key.
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(auths[0], "vapid t="), ", k="+st.Key), ".")
	if len(parts) != 3 {
		t.Fatalf("authorization: %q", auths[0])
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	raw, _ := b64.DecodeString(parts[1])
	json.Unmarshal(raw, &claims)
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if claims.Aud != svc.URL || claims.Sub != "https://gtd.example.org" || claims.Exp <= time.Now().Unix() || len(sig) != 64 ||
		!ecdsa.Verify(&key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Errorf("the token: %+v, %d bytes signed", claims, len(sig))
	}

	// An agent needs the user: the notice says who, about what, and what for.
	agent := s.mcp("robin", store.ScopeMCP)
	id := agent.ok("report", map[string]any{"agent": "builder", "session": "run-1", "status": "working", "message": "Started.", "title": "Paint the fence"})["item_id"].(string)
	agent.ok("report", map[string]any{"agent": "builder", "session": "run-1", "status": "needs_you", "need": "Choose the colour", "message": "Two are left."})
	m := wait(2)[1]
	if m.Title != "An agent needs you · builder" || m.Body != "Paint the fence\nChoose the colour" || m.URL != "i/"+id || m.Tag != id {
		t.Errorf("the notice: %+v", m)
	}
	// An item marked "No sharing" is not named on a lock screen.
	robin.ok("PUT", "/api/v1/me/pin", map[string]string{"password": password, "pin": "4711"}, nil)
	var iv ItemView
	robin.ok("GET", "/api/v1/items/"+id, nil, &iv)
	robin.ok("POST", "/api/v1/ops", map[string]any{"space": "robin", "ops": []map[string]any{
		{"type": "patch", "item": id, "base_rev": iv.Rev, "changes": []map[string]any{{"field": "restrict", "new": "private"}}}}}, nil)
	agent.ok("report", map[string]any{"agent": "builder", "session": "run-1", "status": "done", "message": "Painted green."})
	if m := wait(3)[2]; m.Title != "An agent is done · builder" || m.Body != "" || m.URL != "i/"+id {
		t.Errorf("the notice about an item that is not shared: %+v", m)
	}
	// The push service has forgotten the device: it is dropped.
	mu.Lock()
	gone = true
	mu.Unlock()
	robin.ok("POST", "/api/v1/push/test", nil, &res)
	robin.ok("GET", "/api/v1/push", nil, &st)
	if res.Sent != 0 || res.Failed != 1 || st.Devices != 0 {
		t.Errorf("a forgotten device: %+v, %d devices left", res, st.Devices)
	}
}
