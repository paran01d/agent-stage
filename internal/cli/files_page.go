package cli

import (
	"bytes"
	"html/template"
	"net/http"
)

// loginOutcome is what the callback page shows after the token is saved.
type loginOutcome struct {
	email string
	err   error
}

// loginPage is the loopback page Google redirects to. The callback server
// does not serve the stage UI, so the look is inlined.
var loginPageTmpl = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>stage</title>
  <link rel="icon" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%230c0e12'/%3E%3Crect x='6' y='8' width='20' height='16' rx='3' fill='none' stroke='%235eead4' stroke-width='2'/%3E%3Cpath d='M10 20h12' stroke='%235eead4' stroke-width='2' stroke-linecap='round'/%3E%3C/svg%3E">
  <style>
    :root {
      --bg: #0b0d11;
      --bg-1: #11141a;
      --line: #2a3140;
      --text: #e8edf4;
      --muted: #8b95a7;
      --accent: #5eead4;
      --run: #34d399;
      --err: #f87171;
      --sans: "Segoe UI", "Helvetica Neue", ui-sans-serif, system-ui, sans-serif;
    }
    * { box-sizing: border-box; }
    html, body { margin: 0; min-height: 100%; background: var(--bg); color: var(--text); font: 16px/1.45 var(--sans); }
    .top {
      display: flex; align-items: center; justify-content: space-between;
      padding: 0 16px; height: 52px;
      border-bottom: 1px solid var(--line);
      background: var(--bg-1);
    }
    .brand { display: flex; align-items: center; gap: 10px; letter-spacing: 0.12em; text-transform: lowercase; font-weight: 650; }
    .mark {
      width: 18px; height: 18px; border: 1.5px solid var(--accent); border-radius: 4px;
      box-shadow: inset 0 -7px 0 -5.5px var(--accent);
    }
    .pill {
      font-size: 12px; letter-spacing: 0.04em; text-transform: uppercase;
      border: 1px solid var(--line); border-radius: 999px; padding: 3px 9px;
    }
    .pill.up { color: var(--run); border-color: color-mix(in srgb, var(--run) 40%, var(--line)); }
    .pill.bad { color: var(--err); border-color: color-mix(in srgb, var(--err) 40%, var(--line)); }
    .card { margin: 12vh auto 0; width: min(440px, calc(100% - 32px)); }
    h1 { font-size: 1.6rem; font-weight: 600; margin: 0 0 0.6rem; }
    p { margin: 0; color: var(--muted); }
  </style>
</head>
<body>
  <header class="top">
    <div class="brand"><span class="mark" aria-hidden="true"></span><span class="word">stage</span></div>
    <span class="pill {{.PillClass}}">{{.Pill}}</span>
  </header>
  <main class="card">
    <h1>{{.Title}}</h1>
    <p>{{.Detail}}</p>
  </main>
</body>
</html>
`))

func loginPage(ok bool, title, detail string) string {
	pill, class := "not linked", "bad"
	if ok {
		pill, class = "linked", "up"
	}
	var buf bytes.Buffer
	_ = loginPageTmpl.Execute(&buf, map[string]string{
		"PillClass": class,
		"Pill":      pill,
		"Title":     title,
		"Detail":    detail,
	})
	return buf.String()
}

func writeLoginPage(w http.ResponseWriter, status int, ok bool, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(loginPage(ok, title, detail)))
}

func loginErrText(code string) string {
	switch code {
	case "access_denied":
		return "This Google account is not a test user yet. Add it on the Audience page, then run stage files login again."
	default:
		if code == "" {
			return "Run stage files login again."
		}
		return "Google returned " + code + ". Run stage files login again."
	}
}
