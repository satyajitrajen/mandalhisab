package httpapi_test

import (
	"golang.org/x/crypto/bcrypt"
	"mandalhisab/internal/httpapi"
	"testing"
)

func TestSecuritySettings(t *testing.T) {
	p := database(t)
	seed(t, p)
	c := client{t, httpapi.New(p), ""}
	admin, other := c.login("admin"), c.login("admin")
	const pin = `{"currentPassword":"TestPass!234","pin":"4321","mandalId":"mnd_one"}`
	c.login("collector").call("PUT", "auth/security-pin", pin, 403)
	admin.call("PUT", "auth/security-pin", pin, 200)
	var hash string
	if err := p.QueryRow(t.Context(), "SELECT pin_hash FROM accounts WHERE id='usr_admin'").Scan(&hash); err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte("4321")) != nil {
		t.Fatal("PIN was not saved")
	}
	admin.call("PUT", "auth/password", `{"currentPassword":"bad","newPassword":"NewPassword!234"}`, 403)
	admin.call("PUT", "auth/password", `{"currentPassword":"TestPass!234","newPassword":"NewPassword!234"}`, 200)
	for _, u := range []client{admin, other} {
		u.call("GET", "auth/me", "", 401)
	}
	c.post("auth/login", `{"usernameOrPhone":"admin","password":"TestPass!234"}`, 401)
	c.post("auth/login", `{"usernameOrPhone":"admin","password":"NewPassword!234"}`, 200)
}
