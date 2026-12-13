package main

import (
	"strings"
	"testing"
)

func TestParsePasswd(t *testing.T) {
	input := `root:x:0:0::/root:/bin/bash
soda:x:1000:1000::/home/soda:/usr/bin/fish
nobody:x:65534:65534::/:/usr/bin/nologin
# comment
broken

`
	accts := parsePasswd(strings.NewReader(input))
	if len(accts) != 3 {
		t.Fatalf("got %d accounts, want 3", len(accts))
	}
	if accts[1].name != "soda" || accts[1].uidNum != 1000 || accts[1].home != "/home/soda" {
		t.Errorf("unexpected account: %+v", accts[1])
	}
}

func TestIsNoLogin(t *testing.T) {
	for _, s := range []string{"/usr/bin/nologin", "/sbin/nologin", "/bin/false", "/usr/bin/false"} {
		if !isNoLogin(s) {
			t.Errorf("%s should be treated as no-login", s)
		}
	}
	for _, s := range []string{"/bin/bash", "/usr/bin/fish", "/bin/zsh"} {
		if isNoLogin(s) {
			t.Errorf("%s should be a login shell", s)
		}
	}
}

func TestSummarize(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", "done"},
		{"Looking for updates…\nNothing to update.", "nothing to update"},
		{"Updating 1/2\nUpdating 2/2", "Updating 1/2; Updating 2/2"},
	}
	for _, tc := range tests {
		if got := summarize([]byte(tc.in)); got != tc.want {
			t.Errorf("summarize(%q)=%q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFlatpakArgs(t *testing.T) {
	got := strings.Join(flatpakUpdateArgs("user", false), " ")
	if got != "update --user --noninteractive" {
		t.Errorf("update args = %q", got)
	}
	got = strings.Join(flatpakUpdateArgs("system", true), " ")
	if got != "update --system --no-deploy" {
		t.Errorf("dry-run args = %q", got)
	}
	got = strings.Join(flatpakCleanArgs("user"), " ")
	if got != "uninstall --unused --user --noninteractive" {
		t.Errorf("clean args = %q", got)
	}
}
