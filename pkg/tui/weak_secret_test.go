package tui

import (
	"bytes"
	"strings"
	"testing"
)

// A guessable password is refused in the prompt flow with its reason and
// asked again, as a short one is; so is one holding the login or hostname.
func TestPromptFlowRefusesWeakPassword(t *testing.T) {
	fakeLsblk(t, `{"name":"sdb","path":"/dev/sdb","size":128000000000,"type":"disk"}`)
	var out bytes.Buffer
	Run(answers("1", "", "", "", "", "devbox", "",
		"password1", "password1", // common
		"my-user-pw!", "my-user-pw!", // holds the login ("user")
		"pw-DevBox-1", "pw-DevBox-1", // holds the hostname
		"correct horse", "correct horse", "y"), &out)
	log := out.String()
	if n := strings.Count(log, "too easy to guess"); n != 3 {
		t.Errorf("weak passwords refused %d times, want 3:\n%s", n, log)
	}
	if strings.Count(log, "Password for user") < 4 {
		t.Errorf("the password was not asked again:\n%s", log)
	}
}

func TestPromptNewPassphraseRefusesWeak(t *testing.T) {
	var out bytes.Buffer
	good := "correct horse battery staple"
	got, err := PromptNewPassphrase(answers("12345678", "12345678", good, good), &out)
	if err != nil || got != good {
		t.Fatalf("passphrase = %q, %v", got, err)
	}
	if !strings.Contains(out.String(), "too easy to guess") {
		t.Errorf("weak passphrase not refused:\n%s", out.String())
	}
}

func TestWizardRefusesWeakPassword(t *testing.T) {
	m := newModel(oneDisk())
	m.view, m.width, m.height = viewUserList, 80, 24
	m = send(m, runes("a"))
	m.input.SetValue("ionut")
	m = send(m, enter)
	m = send(m, enter) // no user name
	for _, weak := range []string{"qwertyui", "my-ionut-pw!", "pw-" + m.hostname + "-x"} {
		m.input.SetValue(weak)
		m = send(m, enter)
		if m.formStep != userStepPassword || !strings.Contains(m.formErr, "too easy to guess") {
			t.Errorf("%q accepted: step %d, formErr %q", weak, m.formStep, m.formErr)
		}
	}
	m.input.SetValue("plum-Orbit-47")
	m = send(m, enter)
	if m.formStep != userStepConfirm || m.formErr != "" {
		t.Errorf("a good password refused: step %d, formErr %q", m.formStep, m.formErr)
	}
}

func TestWizardPassphraseRefusesWeak(t *testing.T) {
	m := newModel(oneDisk())
	m.width, m.height = 80, 24
	nm, _ := m.openPassphrasePopup()
	m = nm.(model)
	m.input.SetValue("abcdefgh")
	m = send(m, enter)
	if m.passFirst != "" || !strings.Contains(m.popupErr, "too easy to guess") {
		t.Errorf("weak passphrase accepted: first %q err %q", m.passFirst, m.popupErr)
	}
}
