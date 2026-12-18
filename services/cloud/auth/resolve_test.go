package auth

import (
	"reflect"
	"testing"
)

func TestResolvePrecedence(t *testing.T) {
	cases := []struct {
		name   string
		c      Candidates
		token  string
		source Source
	}{
		{"nothing", Candidates{}, "", SourceNone},
		{"env only (CI, unchanged)", Candidates{Env: "e"}, "e", SourceEnv},
		{"login only", Candidates{Login: "l"}, "l", SourceLogin},
		{"flag only", Candidates{Flag: "f"}, "f", SourceFlag},
		{"login beats a project .env token", Candidates{Login: "l", Env: "e"}, "l", SourceLogin},
		{"an explicit --token beats the login", Candidates{Flag: "f", Login: "l"}, "f", SourceFlag},
		{"--token beats everything", Candidates{Flag: "f", Login: "l", Env: "e"}, "f", SourceFlag},
		{"--token beats env", Candidates{Flag: "f", Env: "e"}, "f", SourceFlag},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token, source := Resolve(tc.c)
			if token != tc.token || source != tc.source {
				t.Errorf("Resolve(%+v) = %q, %q; want %q, %q", tc.c, token, source, tc.token, tc.source)
			}
		})
	}
}

// The order the owner may still pick: login above --token too. Flipping
// Precedence to it must give exactly these answers.
func TestResolveWithLoginFirst(t *testing.T) {
	order := []Source{SourceLogin, SourceFlag, SourceEnv}

	cases := []struct {
		c      Candidates
		source Source
	}{
		{Candidates{Flag: "f", Login: "l", Env: "e"}, SourceLogin},
		{Candidates{Flag: "f", Env: "e"}, SourceFlag},
		{Candidates{Env: "e"}, SourceEnv},
	}

	for _, tc := range cases {
		if _, source := ResolveWith(order, tc.c); source != tc.source {
			t.Errorf("ResolveWith(login first, %+v) = %q; want %q", tc.c, source, tc.source)
		}
	}
}

func TestOverridden(t *testing.T) {
	c := Candidates{Flag: "f", Login: "l", Env: "e"}

	if got := Overridden(c, SourceFlag); !reflect.DeepEqual(got, []Source{SourceLogin, SourceEnv}) {
		t.Errorf("unexpected overridden sources for flag: %v", got)
	}
	if got := Overridden(Candidates{Login: "l", Env: "e"}, SourceLogin); !reflect.DeepEqual(got, []Source{SourceEnv}) {
		t.Errorf("unexpected overridden sources for login: %v", got)
	}
	if got := Overridden(Candidates{Env: "e"}, SourceEnv); got != nil {
		t.Errorf("expected nothing overridden; got %v", got)
	}
}
