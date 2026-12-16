package auth

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Credential is what `kool cloud login` stores for one Kool.dev Cloud API:
// the user-level token and who it belongs to. The token is shown nowhere.
type Credential struct {
	APIURL    string `json:"api_url"`
	Token     string `json:"token"`
	TokenID   int64  `json:"token_id,omitempty"`
	TokenName string `json:"token_name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	// Origin is how it was stored: OriginDevice (the browser flow, a login
	// token kool may revoke) or OriginPasted (--with-token: an API token
	// kool never revokes)
	Origin    string     `json:"origin,omitempty"`
	UserName  string     `json:"user_name,omitempty"`
	UserEmail string     `json:"user_email,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Origins of a credential
const (
	OriginDevice = "device"
	OriginPasted = "pasted"
)

// Revocable tells whether logout may revoke the token on Kool.dev Cloud:
// only a login the browser flow minted, never a pasted API token
func (c *Credential) Revocable() bool {
	return c.Origin == OriginDevice
}

// Expired tells whether the credential's token expired at now
func (c *Credential) Expired(now time.Time) bool {
	return c.ExpiresAt != nil && !now.Before(*c.ExpiresAt)
}

// Who is the user the credential acts as: the email, or the name
func (c *Credential) Who() string {
	if c.UserEmail != "" {
		return c.UserEmail
	}
	if c.UserName != "" {
		return c.UserName
	}
	return "your account"
}

// credentialsFile is the file's layout: one login per API URL, so a login
// on a self-hosted or local panel never replaces the kool.dev one
type credentialsFile struct {
	Version int                   `json:"version"`
	Logins  map[string]Credential `json:"logins"`
}

const (
	credentialsDirMode  os.FileMode = 0o700
	credentialsFileMode os.FileMode = 0o600
)

// Path is where the credentials are kept: ~/.kool/credentials.json, next to
// the CLI's other per-user files (~/.kool/proxy)
func Path(home string) string {
	if strings.TrimSpace(home) == "" {
		return ""
	}

	return filepath.Join(home, ".kool", "credentials.json")
}

// key normalizes an API URL into the file's key
func key(apiURL string) string {
	return strings.TrimRight(strings.TrimSpace(apiURL), "/")
}

// Load returns the login stored for apiURL, or nil when there is none
func Load(home, apiURL string) (*Credential, error) {
	file, err := read(home)
	if err != nil || file == nil {
		return nil, err
	}

	c, ok := file.Logins[key(apiURL)]
	if !ok || c.Token == "" {
		return nil, nil
	}

	return &c, nil
}

// Save stores c as the login for its API URL, replacing any other. The file
// is written to a temporary file and renamed, mode 0600 in a 0700 directory.
func Save(home string, c Credential) error {
	path := Path(home)
	if path == "" {
		return errors.New("cannot store the login: no home directory")
	}

	file, err := read(home)
	if err != nil {
		return err
	}
	if file == nil {
		file = &credentialsFile{}
	}
	if file.Logins == nil {
		file.Logins = map[string]Credential{}
	}

	c.APIURL = key(c.APIURL)
	file.Version = 1
	file.Logins[c.APIURL] = c

	return write(path, file)
}

// Delete removes the login stored for apiURL; deleting a missing one is
// not an error. The file goes away with its last login.
func Delete(home, apiURL string) error {
	file, err := read(home)
	if err != nil || file == nil {
		return err
	}

	delete(file.Logins, key(apiURL))

	if len(file.Logins) == 0 {
		if err = os.Remove(Path(home)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	return write(Path(home), file)
}

func read(home string) (*credentialsFile, error) {
	path := Path(home)
	if path == "" {
		return nil, nil
	}

	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	// Keep the file private even if something widened it, as on every read
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		if err = os.Chmod(path, credentialsFileMode); err != nil {
			return nil, fmt.Errorf("%s is readable by others and could not be made private: %v", path, err)
		}
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	file := &credentialsFile{}
	if err = json.Unmarshal(raw, file); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON (remove it and run kool cloud login again): %v", path, err)
	}

	return file, nil
}

func write(path string, file *credentialsFile) (err error) {
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, credentialsDirMode); err != nil {
		return
	}

	// An existing ~/.kool (it also holds the proxy's files) is kept as it
	// is, except that nobody else may write to it: whoever can could
	// replace the credentials file.
	if runtime.GOOS != "windows" {
		var info os.FileInfo
		if info, err = os.Stat(dir); err != nil {
			return
		}
		if perm := info.Mode().Perm(); perm&0o022 != 0 {
			if err = os.Chmod(dir, perm&^0o022); err != nil {
				return fmt.Errorf("%s is writable by others and could not be fixed: %v", dir, err)
			}
		}
	}

	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return
	}

	tmp, err := os.CreateTemp(dir, ".credentials-*.json")
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()

	if err = tmp.Chmod(credentialsFileMode); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return
	}
	if _, err = tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if err = tmp.Close(); err != nil {
		return
	}

	return os.Rename(tmp.Name(), path)
}
