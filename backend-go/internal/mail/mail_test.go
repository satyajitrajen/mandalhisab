package mail

import (
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	s := SMTP{From: netmail.Address{Name: "मंडळ", Address: "no-reply@example.test"}}
	raw, err := s.render(Message{To: "a@example.test", Subject: "पासवर्ड रीसेट", Text: "नमस्कार\nकोड", HTML: "<p>कोड</p>"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if subject != "पासवर्ड रीसेट" {
		t.Error(subject)
	}
	_, p, _ := mime.ParseMediaType(m.Header.Get("Content-Type"))
	part, err := multipart.NewReader(m.Body, p["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(part); strings.ReplaceAll(string(body), "\r\n", "\n") != "नमस्कार\nकोड" {
		t.Errorf("%q", body)
	}
	if _, err = s.render(Message{To: "a@example.test\r\nBcc: b@example.test"}); err == nil {
		t.Error("header injection accepted")
	}
}
