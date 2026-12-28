package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"io"
	"net/http"
	"strings"

	"mandalhisab/internal/identity"
	"mandalhisab/internal/mail"
)

var resetEmail = template.Must(template.New("reset").Parse(`<!doctype html><html lang="{{.Lang}}"><body style="font:16px/1.5 sans-serif;color:#2f2622">
<h1 style="font-size:20px">{{.Subject}}</h1><p>{{.Hello}} {{.Name}},</p><p>{{.Intro}}</p>
<p><a href="{{.Link}}" style="display:inline-block;padding:12px 20px;background:#bf4a15;color:#fff;text-decoration:none;border-radius:8px">{{.Button}}</a></p>
<p>{{.Paste}}</p><p style="font-family:monospace;word-break:break-all;background:#faf7f0;padding:12px">{{.Code}}</p>
<p>{{.Ignore}}</p></body></html>`))

func resetMessage(origin string, r identity.Reset) mail.Message {
	v := map[string]string{
		"Lang": "en", "Subject": "Reset your MandalHishob password", "Hello": "Hello",
		"Intro":  "We received a request to reset your password. This link works once and expires in 60 minutes.",
		"Button": "Reset password", "Paste": "Or paste this code into the app:",
		"Ignore": "If you did not ask for this, ignore this email. Your password will not change.",
	}
	if r.Language == "mr" {
		v = map[string]string{
			"Lang": "mr", "Subject": "मंडळ हिशोब पासवर्ड रीसेट करा", "Hello": "नमस्कार",
			"Intro":  "पासवर्ड रीसेट करण्याची विनंती मिळाली आहे. ही लिंक एकदाच वापरता येते आणि ६० मिनिटांत संपते.",
			"Button": "पासवर्ड रीसेट करा", "Paste": "किंवा हा कोड अॅपमध्ये पेस्ट करा:",
			"Ignore": "तुम्ही ही विनंती केली नसेल तर या ईमेलकडे दुर्लक्ष करा. तुमचा पासवर्ड बदलणार नाही.",
		}
	}
	// A fragment stays in the browser and never reaches server or proxy logs.
	v["Name"], v["Code"], v["Link"] = r.Name, r.Code, strings.TrimRight(origin, "/")+"/reset-password#"+r.Code
	var html bytes.Buffer
	_ = resetEmail.Execute(&html, v)
	text := strings.Join([]string{v["Hello"] + " " + r.Name + ",", v["Intro"], v["Link"], v["Paste"], r.Code, v["Ignore"]}, "\n\n")
	return mail.Message{To: r.Email, Subject: v["Subject"], Text: text, HTML: html.String()}
}

const resetScript = `
const $=id=>document.getElementById(id),form=$('form'),note=$('note');
const code=location.hash.slice(1);
if(code){$('code').value=code;history.replaceState(null,'',location.pathname);}
const say=(text,bad)=>{note.textContent=text;note.className=bad?'bad':'ok';};
form.addEventListener('submit',async e=>{
 e.preventDefault();
 const token=$('code').value.trim(),p=$('new').value,n=Array.from(p).length;
 if(token.length<32)return say('ईमेलमधील पूर्ण कोड पेस्ट करा · Paste the full code from your email',true);
 if(n<8||n>64||!/\p{L}/u.test(p)||!/\p{N}/u.test(p))return say('८–६४ अक्षरे, त्यात अक्षर व अंक हवेत · Use 8–64 characters with letters and numbers',true);
 if(p!==$('again').value)return say('पासवर्ड जुळत नाहीत · Passwords do not match',true);
 $('go').disabled=true;
 try{
  const r=await fetch('/api/v2/auth/reset-password',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({token,newPassword:p})});
  if(r.ok){form.hidden=true;return say('पासवर्ड बदलला. आता अॅपमध्ये लॉगिन करा · Password changed. You can now sign in to the app.');}
  const b=await r.json().catch(()=>null),f=b&&b.error&&b.error.details&&b.error.details[0];
  if(f&&f.field==='token')say('कोड चुकीचा आहे किंवा त्याची मुदत संपली आहे · This code is invalid or has expired',true);
  else say((f&&f.issue)||(b&&b.error&&b.error.message)||'पुन्हा प्रयत्न करा · Try again',true);
 }catch(_){say('पुन्हा प्रयत्न करा · Could not connect. Try again.',true);}
 $('go').disabled=false;
});
`

const resetHTML = `<!doctype html><html lang="mr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>पासवर्ड रीसेट · Reset password</title><style>
body{font:1rem/1.5 system-ui,sans-serif;margin:0;background:#faf7f0;color:#2f2622}
main{margin:3rem auto;max-width:24rem;padding:2rem;background:#fff;border-top:5px solid #bf4a15}
h1{font-size:1.3rem;margin:0 0 1rem}label{display:block;margin:1rem 0 .3rem;font-size:.9rem}
input,button{box-sizing:border-box;width:100%;padding:.75rem;font:inherit;border:1px solid #a08c7e;border-radius:8px}
button{margin-top:1.5rem;background:#bf4a15;color:#fff;border:0}button:disabled{opacity:.6}
.bad{color:#ad2517}.ok{color:#1d6b35}
</style></head><body><main><h1>पासवर्ड रीसेट · Reset password</h1>
<form id="form" novalidate>
<label for="code">रीसेट कोड · Reset code</label><input id="code" autocomplete="off" autocapitalize="off" spellcheck="false" maxlength="128">
<label for="new">नवीन पासवर्ड · New password (8–64, letters and numbers)</label><input id="new" type="password" autocomplete="new-password" maxlength="128">
<label for="again">पुन्हा लिहा · Repeat password</label><input id="again" type="password" autocomplete="new-password" maxlength="128">
<button id="go">पासवर्ड बदला · Change password</button></form><p id="note" role="status"></p>
</main><script>` + resetScript + `</script></body></html>`

var resetPolicy = func() string {
	sum := sha256.Sum256([]byte(resetScript))
	return "default-src 'none'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'; script-src 'sha256-" +
		base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

func resetPage(w http.ResponseWriter, _ *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Content-Security-Policy", resetPolicy)
	_, _ = io.WriteString(w, resetHTML)
}
