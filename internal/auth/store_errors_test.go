package auth

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/keychain"
)

// errRefused is what go-keyring returns on macOS when the keychain would have
// to ask the user: the security tool exits with status 36 and prints nothing.
var errRefused = errors.New("exit status 36")

// lockedBackend behaves like a locked macOS keychain that cannot ask the user
// to unlock it. Finding out that an item is missing works, and so does deleting
// one. Reading a secret and writing one are refused.
type lockedBackend struct{ items map[string]bool }

func (b *lockedBackend) Get(s, u string) (string, error) {
	if !b.items[s+"|"+u] {
		return "", keychain.ErrNotFound
	}
	return "", errRefused
}

func (b *lockedBackend) Set(string, string, string) error { return errRefused }

func (b *lockedBackend) Delete(s, u string) error {
	if !b.items[s+"|"+u] {
		return keychain.ErrNotFound
	}
	delete(b.items, s+"|"+u)
	return nil
}

// undeletableBackend refuses to delete.
type undeletableBackend struct{ lockedBackend }

func (b *undeletableBackend) Delete(string, string) error { return errRefused }

func newLockedStore(items ...string) *Store {
	present := map[string]bool{}
	for _, item := range items {
		present[item] = true
	}
	return NewStore(&keychain.Keychain{
		Backend:       &lockedBackend{items: present},
		Service:       "vip-next-cli",
		LegacyService: "vip-go-cli",
	})
}

func requireCredentialStoreError(t *testing.T, err error, want string) {
	t.Helper()
	var storeErr *CredentialStoreError
	if !errors.As(err, &storeErr) {
		t.Fatalf("error = %v (%T), want *CredentialStoreError", err, err)
	}
	if !errors.Is(err, errRefused) {
		t.Errorf("error does not wrap the backend error: %v", err)
	}
	if err.Error() != want {
		t.Errorf("error = %q\nwant    %q", err.Error(), want)
	}
}

const (
	readRefused   = "unable to read VIP-CLI credentials from the system keychain: exit status 36; to authenticate without the keychain, set VIP_CLI_TOKEN to a Personal Access Token from https://dashboard.wpvip.com/me/cli/token"
	saveRefused   = "unable to save VIP-CLI credentials to the system keychain: exit status 36; to authenticate without the keychain, set VIP_CLI_TOKEN to a Personal Access Token from https://dashboard.wpvip.com/me/cli/token"
	removeRefused = "unable to remove VIP-CLI credentials from the system keychain: exit status 36; retry from a session with keychain access, or delete the \"vip-next-cli\" entry from your system keychain"
	revokeRefused = "unable to read VIP-CLI credentials from the system keychain to revoke them: exit status 36; the stored token was kept; retry from a session with keychain access, or delete the \"vip-next-cli\" entry from your system keychain, which leaves the token valid"
	recordRefused = "unable to record the logout in the system keychain: exit status 36; retry from a session with keychain access"
)

func TestResolveExplainsKeychainRefusalForLegacyNodeLogin(t *testing.T) {
	t.Setenv(EnvironmentTokenName, "")
	// Logged in with the Node CLI only, so vip-next falls back to its token.
	_, err := newLockedStore("vip-go-cli|vip-go-cli").Resolve()

	requireCredentialStoreError(t, err, readRefused)
}

func TestResolveExplainsKeychainRefusalForPrimaryLogin(t *testing.T) {
	t.Setenv(EnvironmentTokenName, "")

	_, err := newLockedStore("vip-next-cli|vip-next-cli").Resolve()

	requireCredentialStoreError(t, err, readRefused)
}

func TestResolveWithoutAnyStoredTokenIsNotAKeychainError(t *testing.T) {
	t.Setenv(EnvironmentTokenName, "")

	if _, err := newLockedStore().Resolve(); !errors.Is(err, ErrNoToken) {
		t.Fatalf("Resolve error = %v, want ErrNoToken", err)
	}
}

func TestSaveExplainsKeychainRefusal(t *testing.T) {
	requireCredentialStoreError(t, newLockedStore().Save("jwt.payload.sig"), saveRefused)
}

func TestDeleteExplainsKeychainRefusal(t *testing.T) {
	s := newLockedStore()
	s.K.Backend = &undeletableBackend{}

	requireCredentialStoreError(t, s.Delete(), removeRefused)
}

// Delete also turns off the fallback to the Node CLI's token, which is a write.
// With no vip-next entry left, the error must not say to delete it.
func TestDeleteExplainsRefusalToDisableTheFallback(t *testing.T) {
	requireCredentialStoreError(t, newLockedStore("vip-next-cli|vip-next-cli").Delete(), recordRefused)
	requireCredentialStoreError(t, newLockedStore().Delete(), recordRefused)
}

func TestCredentialRevocationErrorSaysTheTokenWasKept(t *testing.T) {
	_, err := newLockedStore("vip-next-cli|vip-next-cli").LoadPrimary()

	requireCredentialStoreError(t, CredentialRevocationError(err), revokeRefused)
}

func TestCredentialStoreErrorPunctuatesNativeMessages(t *testing.T) {
	err := newLockedStore().storeError(credentialRead, errors.New("Access is denied.\r\n"))

	if !strings.Contains(err.Error(), "keychain: Access is denied; to authenticate") {
		t.Errorf("error = %q", err.Error())
	}
}

// The headless-Linux file store is not a keychain, and its own errors already
// say what is wrong.
func TestCredentialFileErrorsDoNotBlameTheKeychain(t *testing.T) {
	t.Setenv(EnvironmentTokenName, "")
	// A regular file where the directory should be makes every access fail.
	notADir := filepath.Join(t.TempDir(), "vip")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := NewStore(&keychain.Keychain{
		Backend:       &keychain.FileBackend{Dir: notADir},
		Service:       "vip-next-cli",
		LegacyService: "vip-go-cli",
	})

	_, readErr := s.LoadPrimary()
	for name, err := range map[string]error{
		"read":   readErr,
		"save":   s.Save("jwt.payload.sig"),
		"remove": s.Delete(),
		"revoke": CredentialRevocationError(readErr),
	} {
		var pathErr *fs.PathError
		if !errors.As(err, &pathErr) {
			t.Errorf("%s error = %v (%T), want the file error", name, err, err)
			continue
		}
		if strings.Contains(err.Error(), "keychain") {
			t.Errorf("%s error blames the keychain: %q", name, err.Error())
		}
	}
}
