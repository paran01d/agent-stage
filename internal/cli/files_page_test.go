package cli

import (
	"strings"
	"testing"
)

func TestLoginPageMatchesStageAndEscapes(t *testing.T) {
	page := loginPage(true, "Drive is linked", `Signed in as a <b> & "x". You can close this tab.`)
	if !strings.Contains(page, `class="pill up">linked</span>`) {
		t.Fatalf("success pill missing:\n%s", page)
	}
	if !strings.Contains(page, "<h1>Drive is linked</h1>") {
		t.Fatal("title")
	}
	if strings.Contains(page, "<b>") || !strings.Contains(page, "a &lt;b&gt;") {
		t.Fatal("detail was not escaped")
	}
	if !strings.Contains(page, "--accent: #5eead4") || !strings.Contains(page, `class="mark"`) {
		t.Fatal("stage chrome missing")
	}
	bad := loginPage(false, "Drive was not linked", "nope")
	if !strings.Contains(bad, `class="pill bad">not linked</span>`) {
		t.Fatal("failure pill")
	}
}

func TestLoginErrText(t *testing.T) {
	if !strings.Contains(loginErrText("access_denied"), "test user") {
		t.Fatal(loginErrText("access_denied"))
	}
	if !strings.Contains(loginErrText("invalid_scope"), "invalid_scope") {
		t.Fatal(loginErrText("invalid_scope"))
	}
}
