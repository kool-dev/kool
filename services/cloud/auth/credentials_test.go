package auth

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestCredentialsRoundTrip(t *testing.T) {
	home := t.TempDir()
	expires := time.Now().Add(90 * 24 * time.Hour).UTC().Truncate(time.Second)

	if c, err := Load(home, "https://kool.dev/api"); err != nil || c != nil {
		t.Fatalf("expected no login yet; got %v, %v", c, err)
	}

	if err := Save(home, Credential{APIURL: "https://kool.dev/api/", Token: "secret", UserEmail: "dev@example.com", ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}

	c, err := Load(home, "https://kool.dev/api")
	if err != nil || c == nil {
		t.Fatalf("expected the login back; got %v, %v", c, err)
	}
	if c.Token != "secret" || c.Who() != "dev@example.com" || !c.ExpiresAt.Equal(expires) {
		t.Errorf("unexpected credential: %+v", c)
	}

	// another API keeps its own login
	if err = Save(home, Credential{APIURL: "http://localhost/api", Token: "local"}); err != nil {
		t.Fatal(err)
	}
	if c, _ = Load(home, "https://kool.dev/api"); c == nil || c.Token != "secret" {
		t.Errorf("expected the kool.dev login to stay; got %+v", c)
	}

	if runtime.GOOS != "windows" {
		info, _ := os.Stat(Path(home))
		if info.Mode().Perm() != 0o600 {
			t.Errorf("expected the credentials file at 0600; got %v", info.Mode().Perm())
		}
		dir, _ := os.Stat(home + "/.kool")
		if dir.Mode().Perm() != 0o700 {
			t.Errorf("expected the directory at 0700; got %v", dir.Mode().Perm())
		}
	}

	if err = Delete(home, "https://kool.dev/api"); err != nil {
		t.Fatal(err)
	}
	if c, _ = Load(home, "https://kool.dev/api"); c != nil {
		t.Errorf("expected the login gone; got %+v", c)
	}
	if err = Delete(home, "http://localhost/api"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(Path(home)); !os.IsNotExist(err) {
		t.Errorf("expected the file removed with its last login; got %v", err)
	}
	if err = Delete(home, "http://localhost/api"); err != nil {
		t.Errorf("deleting a missing login must not fail: %v", err)
	}
}

func TestCredentialsFileIsMadePrivateAgain(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}

	home := t.TempDir()
	if err := Save(home, Credential{APIURL: "https://kool.dev/api", Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(Path(home), 0o644)

	if _, err := Load(home, "https://kool.dev/api"); err != nil {
		t.Fatal(err)
	}

	if info, _ := os.Stat(Path(home)); info.Mode().Perm() != 0o600 {
		t.Errorf("expected the file back at 0600; got %v", info.Mode().Perm())
	}
}

func TestCredentialExpired(t *testing.T) {
	now := time.Now()
	past, future := now.Add(-time.Minute), now.Add(time.Minute)

	if (&Credential{}).Expired(now) {
		t.Error("a credential without expiry never expires")
	}
	if !(&Credential{ExpiresAt: &past}).Expired(now) {
		t.Error("expected expired")
	}
	if (&Credential{ExpiresAt: &future}).Expired(now) {
		t.Error("expected not expired")
	}
}

func TestNoHomeNoLogin(t *testing.T) {
	if c, err := Load("", "https://kool.dev/api"); c != nil || err != nil {
		t.Errorf("expected no login without a home; got %v, %v", c, err)
	}
	if err := Save("", Credential{Token: "x"}); err == nil {
		t.Error("expected an error saving without a home")
	}
}

func TestSaveTightensAWritableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no unix modes")
	}

	home := t.TempDir()
	if err := os.MkdirAll(home+"/.kool", 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(home+"/.kool", 0o777)

	if err := Save(home, Credential{APIURL: "https://kool.dev/api", Token: "secret"}); err != nil {
		t.Fatal(err)
	}

	if info, _ := os.Stat(home + "/.kool"); info.Mode().Perm()&0o022 != 0 {
		t.Errorf("expected nobody else able to write to ~/.kool; got %v", info.Mode().Perm())
	}
}
