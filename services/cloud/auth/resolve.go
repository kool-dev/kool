// Package auth holds how the kool CLI authenticates with Kool.dev Cloud: the
// credential `kool cloud login` stores, and which token a command uses.
package auth

// Source is where the token a command uses comes from
type Source string

const (
	// SourceFlag is the --token flag
	SourceFlag Source = "flag"
	// SourceLogin is the credential `kool cloud login` stored
	SourceLogin Source = "login"
	// SourceEnv is the KOOL_API_TOKEN environment variable (a project's
	// .env included)
	SourceEnv Source = "env"
	// SourceNone is no token at all
	SourceNone Source = ""
)

// Precedence lists the token sources, the one that wins first.
//
// An explicit --token wins; otherwise your login wins over KOOL_API_TOKEN,
// so a project .env that sets KOOL_API_TOKEN does not override who you
// logged in as on your machine. With no login, KOOL_API_TOKEN is used as
// before, so CI is unchanged. To change the order, reorder this list: the
// table tests in resolve_test.go say what each order means.
var Precedence = []Source{SourceFlag, SourceLogin, SourceEnv}

// Candidates are the tokens available to a command, by source; an empty
// one is absent
type Candidates struct {
	Flag  string
	Login string
	Env   string
}

func (c Candidates) get(source Source) string {
	switch source {
	case SourceFlag:
		return c.Flag
	case SourceLogin:
		return c.Login
	case SourceEnv:
		return c.Env
	}

	return ""
}

// Resolve picks the token a command uses, following Precedence
func Resolve(c Candidates) (token string, source Source) {
	return ResolveWith(Precedence, c)
}

// ResolveWith picks the token following the given order
func ResolveWith(order []Source, c Candidates) (token string, source Source) {
	for _, s := range order {
		if t := c.get(s); t != "" {
			return t, s
		}
	}

	return "", SourceNone
}

// Overridden lists the sources that had a token but lost to source, in
// precedence order: what the CLI tells the user it is not using
func Overridden(c Candidates, source Source) (lost []Source) {
	passed := false
	for _, s := range Precedence {
		if s == source {
			passed = true
			continue
		}
		if passed && c.get(s) != "" {
			lost = append(lost, s)
		}
	}

	return
}
