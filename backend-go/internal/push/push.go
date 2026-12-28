// Package push sends messages through Firebase Cloud Messaging's HTTP v1 API.
package push

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ErrUnregistered means the device no longer accepts messages for this token.
var ErrUnregistered = errors.New("device token is no longer registered")

type Message struct {
	Token, Title, Body string
	Data               map[string]string
}

type Firebase struct {
	Project, Email string
	Key            *rsa.PrivateKey
	// Overridden in tests.
	AuthURL, SendURL string

	mu     sync.Mutex
	access string
	until  time.Time
}

var client = &http.Client{Timeout: 15 * time.Second}

// Parse reads a service account file. Its contents never reach an error message.
func Parse(raw []byte) (*Firebase, error) {
	var v struct {
		Type       string `json:"type"`
		ProjectID  string `json:"project_id"`
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Type != "service_account" || v.ProjectID == "" || v.Email == "" {
		return nil, errors.New("not a Firebase service account file")
	}
	block, _ := pem.Decode([]byte(v.PrivateKey))
	if block == nil {
		return nil, errors.New("the service account has no private key")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	private, ok := key.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, errors.New("the service account key is not an RSA key")
	}
	return &Firebase{Project: v.ProjectID, Email: v.Email, Key: private,
		AuthURL: "https://oauth2.googleapis.com/token",
		SendURL: "https://fcm.googleapis.com/v1/projects/" + url.PathEscape(v.ProjectID) + "/messages:send"}, nil
}

func (f *Firebase) token(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Now().Before(f.until) {
		return f.access, nil
	}
	now := time.Now().Unix()
	claims, _ := json.Marshal(map[string]any{"iss": f.Email, "aud": f.AuthURL, "iat": now, "exp": now + 3600,
		"scope": "https://www.googleapis.com/auth/firebase.messaging"})
	enc := base64.RawURLEncoding
	unsigned := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + enc.EncodeToString(sig)}}
	req, err := http.NewRequestWithContext(ctx, "POST", f.AuthURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return "", errors.New("cannot reach Google sign-in")
	}
	defer res.Body.Close()
	var out struct {
		Access  string `json:"access_token"`
		Expires int64  `json:"expires_in"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out) != nil || res.StatusCode != 200 || out.Access == "" {
		return "", fmt.Errorf("Google sign-in answered %d", res.StatusCode)
	}
	f.access, f.until = out.Access, time.Now().Add(time.Duration(out.Expires-120)*time.Second)
	return f.access, nil
}

func (f *Firebase) Send(ctx context.Context, m Message) error {
	access, err := f.token(ctx)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(map[string]any{"message": map[string]any{
		"token": m.Token, "data": m.Data,
		"notification": map[string]string{"title": m.Title, "body": m.Body},
		"android":      map[string]string{"priority": "HIGH"},
	}})
	req, err := http.NewRequestWithContext(ctx, "POST", f.SendURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+access)
	res, err := client.Do(req)
	if err != nil {
		return errors.New("cannot reach Firebase")
	}
	defer res.Body.Close()
	if res.StatusCode == 200 {
		return nil
	}
	var out struct {
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out)
	for _, d := range out.Error.Details {
		if d.Code == "UNREGISTERED" || d.Code == "SENDER_ID_MISMATCH" {
			return ErrUnregistered
		}
	}
	return fmt.Errorf("Firebase answered %d", res.StatusCode)
}
