package push

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFirebase(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	account, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "demo", "client_email": "x@example.test",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	f, err := Parse(account)
	if err != nil {
		t.Fatal(err)
	}
	signIns := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			signIns++
			if strings.Count(r.FormValue("assertion"), ".") != 2 {
				t.Error("missing assertion")
			}
			w.Write([]byte(`{"access_token":"abc","expires_in":3600}`))
			return
		}
		var b struct {
			Message struct {
				Token        string
				Notification struct{ Title string }
			}
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || r.Header.Get("Authorization") != "Bearer abc" || b.Message.Notification.Title != "नमस्कार" {
			t.Error("unexpected message")
		}
		switch b.Message.Token {
		case "gone":
			w.WriteHeader(404)
			w.Write([]byte(`{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`))
		case "busy":
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	f.AuthURL, f.SendURL = srv.URL+"/token", srv.URL+"/send"
	send := func(token string) error {
		return f.Send(t.Context(), Message{Token: token, Title: "नमस्कार", Body: "x"})
	}
	if err := send("ok"); err != nil {
		t.Error(err)
	}
	if err := send("gone"); !errors.Is(err, ErrUnregistered) {
		t.Error(err)
	}
	if err := send("busy"); err == nil || errors.Is(err, ErrUnregistered) {
		t.Error("a temporary failure must not drop the device", err)
	}
	if signIns != 1 {
		t.Error("access token was not reused", signIns)
	}
	if _, err := Parse([]byte(`{"type":"authorized_user"}`)); err == nil {
		t.Error("accepted another credential type")
	}
}
