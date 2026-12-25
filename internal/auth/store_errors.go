package auth

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Automattic/vip/internal/keychain"
)

// credentialOp names what the Store was doing when the credential store failed.
type credentialOp string

const (
	credentialRead   credentialOp = "read VIP-CLI credentials from the system keychain"
	credentialSave   credentialOp = "save VIP-CLI credentials to the system keychain"
	credentialRemove credentialOp = "remove VIP-CLI credentials from the system keychain"
	credentialRevoke credentialOp = "read VIP-CLI credentials from the system keychain to revoke them"
	// Logging out also turns off the fallback to the Node CLI's token.
	credentialRecordLogout credentialOp = "record the logout in the system keychain"
)

// CredentialStoreError reports that the credential store refused an operation
// on a stored credential for a reason other than the credential being absent.
//
// The message does not guess why. On macOS go-keyring passes on only the exit
// status of the security tool, and 36 means that the keychain would have had to
// ask the user, whether to unlock it or to let the tool read the item. The Node
// CLI reports the same failures with KeychainError in src/lib/token.ts.
type CredentialStoreError struct {
	op      credentialOp
	service string
	Err     error
}

func (e *CredentialStoreError) Error() string {
	reason := strings.TrimSuffix(strings.TrimSpace(e.Err.Error()), ".")
	return fmt.Sprintf("unable to %s: %s; %s", e.op, reason, e.advice())
}

func (e *CredentialStoreError) advice() string {
	const retry = "retry from a session with keychain access"
	// VIP_CLI_TOKEN does not log anyone out, so a failed logout must not suggest it.
	removeByHand := fmt.Sprintf("%s, or delete the %q entry from your system keychain", retry, e.service)
	switch e.op {
	case credentialRemove:
		return removeByHand
	case credentialRevoke:
		return "the stored token was kept; " + removeByHand + ", which leaves the token valid"
	case credentialRecordLogout:
		return retry
	default:
		return fmt.Sprintf("to authenticate without the keychain, set %s to a Personal Access Token from %s", EnvironmentTokenName, TokenURL)
	}
}

func (e *CredentialStoreError) Unwrap() error { return e.Err }

// storeError explains a failed operation on the system keychain. It leaves nil
// alone so call sites can pass any backend result through, and leaves errors
// of the headless-Linux credential file alone because they name the problem.
func (s *Store) storeError(op credentialOp, err error) error {
	if _, isFile := s.K.Backend.(*keychain.FileBackend); err == nil || isFile {
		return err
	}
	return &CredentialStoreError{op: op, service: s.K.Service, Err: err}
}

// CredentialRevocationError restates a failed read as the logout it stopped.
func CredentialRevocationError(err error) error {
	var storeErr *CredentialStoreError
	if errors.As(err, &storeErr) {
		return &CredentialStoreError{op: credentialRevoke, service: storeErr.service, Err: storeErr.Err}
	}
	return err
}
