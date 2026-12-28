package commands

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/auth"
	"github.com/Automattic/vip/internal/keychain"
	"github.com/Automattic/vip/internal/rechallenge"
)

// lockedLogoutBackend behaves like a locked macOS keychain that cannot ask the
// user to unlock it: reading a stored secret and writing one are refused, but
// deleting one works.
type lockedLogoutBackend struct{ memBackendLogout }

func (b *lockedLogoutBackend) Get(s, u string) (string, error) {
	if _, err := b.memBackendLogout.Get(s, u); err != nil {
		return "", err
	}
	return "", errors.New("exit status 36")
}

func (b *lockedLogoutBackend) Set(string, string, string) error {
	return errors.New("exit status 36")
}

// A token that cannot be read cannot be revoked. Deleting it anyway would
// leave it valid on the server with no local copy.
func TestLogoutCmdKeepsTokenItCannotRead(t *testing.T) {
	t.Setenv("VIP_CLI_TOKEN", "")
	revoked := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		revoked = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	elevated := rechallenge.ServiceNameForHost(srv.URL)
	backend := &lockedLogoutBackend{memBackendLogout{store: map[string]string{
		"vip-next-cli|vip-next-cli": "stored-token",
		elevated + "|" + elevated:   "cached-elevation",
	}}}
	k := &keychain.Keychain{Backend: backend, Service: "vip-next-cli", LegacyService: "vip-go-cli"}

	out, err := runLogoutCmd(t, srv, k)

	var storeErr *auth.CredentialStoreError
	if !errors.As(err, &storeErr) {
		t.Fatalf("logout error = %v (%T), want *auth.CredentialStoreError", err, err)
	}
	if !strings.HasPrefix(err.Error(), "unable to read VIP-CLI credentials from the system keychain to revoke them: exit status 36; the stored token was kept;") {
		t.Errorf("logout error = %q", err.Error())
	}
	if strings.Contains(out, "You are now logged out.") {
		t.Errorf("logout claimed success: %q", out)
	}
	if revoked {
		t.Error("logout revoked a token it could not read")
	}
	if got := backend.store["vip-next-cli|vip-next-cli"]; got != "stored-token" {
		t.Errorf("stored token = %q, want it left in place", got)
	}
	if got := backend.store[elevated+"|"+elevated]; got != "cached-elevation" {
		t.Errorf("cached elevation = %q, want it left in place", got)
	}
}

// Logged in with the Node CLI only: there is no vip-next token to remove, but
// logout must still turn off the fallback to the Node token, which is a write.
func TestLogoutCmdReportsThatItCannotDisableTheFallback(t *testing.T) {
	t.Setenv("VIP_CLI_TOKEN", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("logout must not revoke the Node CLI's token")
	}))
	defer srv.Close()
	backend := &lockedLogoutBackend{memBackendLogout{store: map[string]string{
		"vip-go-cli|vip-go-cli": "node-token",
	}}}
	k := &keychain.Keychain{Backend: backend, Service: "vip-next-cli", LegacyService: "vip-go-cli"}

	out, err := runLogoutCmd(t, srv, k)

	if err == nil || !strings.HasPrefix(err.Error(), "unable to record the logout in the system keychain: exit status 36;") {
		t.Errorf("logout error = %v", err)
	}
	if strings.Contains(out, "You are now logged out.") {
		t.Errorf("logout claimed success: %q", out)
	}
	if got := backend.store["vip-go-cli|vip-go-cli"]; got != "node-token" {
		t.Errorf("Node token = %q, want it left in place", got)
	}
}

// undeletableLogoutBackend lets a stored item be read but not deleted.
type undeletableLogoutBackend struct{ memBackendLogout }

func (b *undeletableLogoutBackend) Delete(string, string) error {
	return errors.New("exit status 36")
}

func TestLogoutCmdReportsTokenItRevokedButCannotRemove(t *testing.T) {
	t.Setenv("VIP_CLI_TOKEN", "")
	revoked := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		revoked = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	k := &keychain.Keychain{
		Backend: &undeletableLogoutBackend{memBackendLogout{store: map[string]string{
			"vip-next-cli|vip-next-cli": "stored-token",
		}}},
		Service:       "vip-next-cli",
		LegacyService: "vip-go-cli",
	}

	out, err := runLogoutCmd(t, srv, k)

	var storeErr *auth.CredentialStoreError
	if !errors.As(err, &storeErr) {
		t.Fatalf("logout error = %v (%T), want *auth.CredentialStoreError", err, err)
	}
	if revoked != "Bearer stored-token" {
		t.Errorf("revoked %q, want the stored token", revoked)
	}
	if strings.Contains(out, "You are now logged out.") {
		t.Errorf("logout claimed success: %q", out)
	}
}
