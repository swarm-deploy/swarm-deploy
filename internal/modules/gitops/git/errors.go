package git

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"syscall"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"golang.org/x/crypto/ssh/knownhosts"
)

// FailureCategory is a stable classification of a Git failure.
type FailureCategory string

const (
	FailureAuthentication      FailureCategory = "authentication"
	FailureAccessDenied        FailureCategory = "access_denied"
	FailureRepositoryNotFound  FailureCategory = "repository_not_found"
	FailureNetwork             FailureCategory = "network"
	FailureTLS                 FailureCategory = "tls"
	FailureSSHHostVerification FailureCategory = "ssh_host_verification"
	FailureOther               FailureCategory = "other"
)

// FailureCode identifies a safe, actionable Git pull failure reason.
type FailureCode string

const (
	FailureCodeAuthentication      FailureCode = "git_authentication_failed"
	FailureCodeAccessDenied        FailureCode = "git_access_denied"
	FailureCodeRepositoryNotFound  FailureCode = "git_repository_not_found"
	FailureCodeDNS                 FailureCode = "git_dns_failed"
	FailureCodeTimeout             FailureCode = "git_timeout"
	FailureCodeConnectionRefused   FailureCode = "git_connection_refused"
	FailureCodeConnectionReset     FailureCode = "git_connection_reset"
	FailureCodeHostUnreachable     FailureCode = "git_host_unreachable"
	FailureCodeNetworkUnreachable  FailureCode = "git_network_unreachable"
	FailureCodeNetworkUnavailable  FailureCode = "git_network_unavailable"
	FailureCodeTLS                 FailureCode = "git_tls_failed"
	FailureCodeHTTP408             FailureCode = "git_http_408"
	FailureCodeHTTP429             FailureCode = "git_http_429"
	FailureCodeHTTP500             FailureCode = "git_http_500"
	FailureCodeHTTP502             FailureCode = "git_http_502"
	FailureCodeHTTP503             FailureCode = "git_http_503"
	FailureCodeHTTP504             FailureCode = "git_http_504"
	FailureCodeUnexpectedEOF       FailureCode = "git_unexpected_eof"
	FailureCodeReferenceNotFound   FailureCode = "git_reference_not_found"
	FailureCodeSSHHostVerification FailureCode = "git_ssh_host_verification_failed"
	FailureCodeLocalRepositoryOpen FailureCode = "git_local_repository_open_failed"
	FailureCodeLocalWorktreeOpen   FailureCode = "git_local_worktree_open_failed"
	FailureCodeLocalHeadRead       FailureCode = "git_local_head_read_failed"
	FailureCodeLocalIndexRead      FailureCode = "git_local_index_read_failed"
	FailureCodeRepositoryLock      FailureCode = "git_repository_lock_timeout"
	FailureCodeOriginMissing       FailureCode = "git_origin_missing"
	FailureCodeOriginMismatch      FailureCode = "git_origin_mismatch"
	FailureCodePullFailed          FailureCode = "git_pull_failed"
)

const (
	localRepositoryOpenDiagnostic = "Local Git repository could not be opened"
	localWorktreeOpenDiagnostic   = "Local Git worktree could not be opened"
	localHeadReadDiagnostic       = "Local Git repository HEAD could not be read"
	localIndexReadDiagnostic      = "Local Git repository index could not be read"
)

var (
	errAuthenticationConfiguration = errors.New("invalid Git authentication configuration")
	errSSHHostVerification         = errors.New("invalid SSH host verification configuration")
)

// PullError contains only a safe failure category and diagnostic.
// The underlying transport error is deliberately not retained because it may
// contain credentials embedded in a remote URL.
type PullError struct {
	category     FailureCategory
	code         FailureCode
	diagnostic   string
	errorTypes   []string
	availability *bool
}

func (e *PullError) Error() string { return e.diagnostic }

// Category returns the stable Git failure classification.
func (e *PullError) Category() FailureCategory { return e.category }

func newLocalPullError(code FailureCode, diagnostic string, err error) error {
	return &PullError{
		category: FailureOther, code: code, diagnostic: diagnostic, errorTypes: gitErrorTypeChain(err),
	}
}

// ClassifyPullError converts transport-specific failures to safe structured errors.
func ClassifyPullError(err error, repository string, authType config.GitAuthType) error {
	if err == nil {
		return nil
	}
	var classified *PullError
	if errors.As(err, &classified) {
		return classified
	}

	category := classifyFailure(err, repository, authType)
	code, diagnostic := safePullDiagnostic(err, category)
	return &PullError{category: category, code: code, diagnostic: diagnostic, errorTypes: gitErrorTypeChain(err),
		availability: failedRemoteAccess(err, category)}
}

// RemoteAvailability returns a confirmed access observation, or nil for a local/ambiguous failure.
// Call this on the classified pull result; a nil error means a successful pull including no-change pulls.
func RemoteAvailability(err error) *bool {
	if err == nil {
		available := true
		return &available
	}
	var classified *PullError
	if errors.As(err, &classified) && classified.availability != nil {
		available := *classified.availability
		return &available
	}
	return nil
}

func failedRemoteAccess(err error, category FailureCategory) *bool {
	// Cancellation and invalid local credentials/known-hosts configuration are not remote observations.
	if category == FailureOther || gitErrorIs(err, context.Canceled) ||
		errors.Is(err, errAuthenticationConfiguration) || errors.Is(err, errSSHHostVerification) {
		return nil
	}
	available := false
	return &available
}

// PullFailure returns the classification and sanitized diagnostic for a pull failure.
func PullFailure(err error) (FailureCategory, string) {
	var classified *PullError
	if errors.As(err, &classified) {
		return classified.category, classified.diagnostic
	}
	return FailureOther, failureDiagnostic(FailureOther)
}

// PullFailureCode returns a stable safe code for a pull failure.
func PullFailureCode(err error) FailureCode {
	var classified *PullError
	if errors.As(err, &classified) && classified.code != "" {
		return classified.code
	}
	category, _ := PullFailure(err)
	return defaultFailureCode(category)
}

// PullFailureTypes returns the safe Go error type chain captured before the raw error was discarded.
func PullFailureTypes(err error) []string {
	var classified *PullError
	if errors.As(err, &classified) {
		return append([]string(nil), classified.errorTypes...)
	}
	return gitErrorTypeChain(err)
}

func classifyFailure(err error, repository string, authType config.GitAuthType) FailureCategory {
	switch {
	case errors.Is(err, errAuthenticationConfiguration):
		return FailureAuthentication
	case errors.Is(err, errSSHHostVerification):
		return FailureSSHHostVerification
	case errors.Is(err, transport.ErrAuthenticationRequired):
		return FailureAuthentication
	case errors.Is(err, transport.ErrAuthorizationFailed):
		return FailureAccessDenied
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return FailureRepositoryNotFound
	}
	if status, ok := gitHTTPStatus(err); ok {
		switch status {
		case http.StatusUnauthorized:
			return FailureAuthentication
		case http.StatusForbidden:
			return FailureAccessDenied
		case http.StatusNotFound:
			return FailureRepositoryNotFound
		case http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusInternalServerError,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return FailureNetwork
		}
	}

	var hostKeyError *knownhosts.KeyError
	if errors.As(err, &hostKeyError) {
		return FailureSSHHostVerification
	}
	var revokedHostKeyError *knownhosts.RevokedError
	if errors.As(err, &revokedHostKeyError) {
		return FailureSSHHostVerification
	}
	if isTLSError(err) {
		return FailureTLS
	}
	var networkError net.Error
	if gitErrorAs(err, &networkError) || gitErrorIs(err, syscall.ECONNREFUSED) || gitErrorIs(err, syscall.ECONNRESET) ||
		gitErrorIs(err, syscall.EHOSTUNREACH) || gitErrorIs(err, syscall.ENETUNREACH) ||
		gitErrorIs(err, context.DeadlineExceeded) || gitErrorIs(err, context.Canceled) {
		return FailureNetwork
	}

	// The SSH protocol does not provide structured Git server error codes. Limit
	// the fallback to SSH transport errors after typed network/host-key checks.
	if authType == config.GitAuthTypeSSH || isSSHRemote(repository) {
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "unable to authenticate") ||
			strings.Contains(message, "no supported methods remain") ||
			strings.Contains(message, "permission denied (publickey") {
			return FailureAuthentication
		}
		var protocolError *pktline.ErrorLine
		if errors.As(err, &protocolError) {
			serverMessage := strings.ToLower(protocolError.Text)
			switch {
			case strings.Contains(serverMessage, "repository not found"),
				strings.Contains(serverMessage, "does not exist"):
				return FailureRepositoryNotFound
			case strings.Contains(serverMessage, "access denied"), strings.Contains(serverMessage, "permission denied"):
				return FailureAccessDenied
			}
		}
	}
	return FailureOther
}

func gitHTTPStatus(err error) (int, bool) {
	type statusCoder interface{ StatusCode() int }
	for current := err; current != nil; current = errors.Unwrap(current) {
		if status, ok := current.(statusCoder); ok {
			return status.StatusCode(), true
		}
		if unexpected, unexpectedOK := current.(*plumbing.UnexpectedError); unexpectedOK {
			if status, statusOK := unexpected.Err.(statusCoder); statusOK {
				return status.StatusCode(), true
			}
		}
	}
	return 0, false
}

// gitErrorIs and gitErrorAs also inspect go-git's UnexpectedError.Err.
// This wrapper is not guaranteed to implement Unwrap on all go-git versions.
func gitErrorIs(err, target error) bool {
	for err != nil {
		if errors.Is(err, target) {
			return true
		}
		unexpected, ok := err.(*plumbing.UnexpectedError)
		if ok {
			err = unexpected.Err
		} else {
			err = errors.Unwrap(err)
		}
	}
	return false
}

func gitErrorAs(err error, target any) bool {
	for err != nil {
		if errors.As(err, target) {
			return true
		}
		unexpected, ok := err.(*plumbing.UnexpectedError)
		if ok {
			err = unexpected.Err
		} else {
			err = errors.Unwrap(err)
		}
	}
	return false
}

func gitErrorTypeChain(err error) []string {
	const maxDepth = 8
	types := make([]string, 0, maxDepth)
	for err != nil && len(types) < maxDepth {
		types = append(types, fmt.Sprintf("%T", err))
		unexpected, ok := err.(*plumbing.UnexpectedError)
		if ok {
			err = unexpected.Err
		} else {
			err = errors.Unwrap(err)
		}
	}
	return types
}

// safePullDiagnostic adds actionable detail from typed errors without persisting
// transport error strings, which may contain Git credentials.
func safePullDiagnostic(err error, category FailureCategory) (FailureCode, string) {
	if gitErrorIs(err, plumbing.ErrReferenceNotFound) || gitErrorIs(err, gogit.NoMatchingRefSpecError{}) {
		return FailureCodeReferenceNotFound, "Git reference was not found"
	}
	var dnsError *net.DNSError
	if gitErrorAs(err, &dnsError) {
		return FailureCodeDNS, "Git repository DNS lookup failed"
	}
	if gitErrorIs(err, context.DeadlineExceeded) {
		return FailureCodeTimeout, "Git repository connection timed out"
	}
	var networkError net.Error
	if gitErrorAs(err, &networkError) && networkError.Timeout() {
		return FailureCodeTimeout, "Git repository connection timed out"
	}
	if gitErrorIs(err, syscall.ECONNREFUSED) {
		return FailureCodeConnectionRefused, "Git repository connection refused"
	}
	if gitErrorIs(err, syscall.ECONNRESET) {
		return FailureCodeConnectionReset, "Git repository connection was reset"
	}
	if gitErrorIs(err, syscall.EHOSTUNREACH) {
		return FailureCodeHostUnreachable, "Git repository host unreachable"
	}
	if gitErrorIs(err, syscall.ENETUNREACH) {
		return FailureCodeNetworkUnreachable, "Git repository network unreachable"
	}
	if isTLSError(err) {
		return FailureCodeTLS, "Git repository TLS connection failed"
	}
	// An unexpected EOF can also come from local Git files. Only a transport
	// error establishes that the remote closed the connection.
	if category == FailureNetwork && gitErrorIs(err, io.ErrUnexpectedEOF) {
		return FailureCodeUnexpectedEOF, "Git remote closed the connection unexpectedly"
	}
	if status, ok := gitHTTPStatus(err); ok {
		switch status {
		case http.StatusRequestTimeout:
			return FailureCodeHTTP408, "Git remote returned HTTP 408 (Request Timeout)"
		case http.StatusTooManyRequests:
			return FailureCodeHTTP429, "Git remote returned HTTP 429 (Too Many Requests)"
		case http.StatusInternalServerError:
			return FailureCodeHTTP500, "Git remote returned HTTP 500 (Internal Server Error)"
		case http.StatusBadGateway:
			return FailureCodeHTTP502, "Git remote returned HTTP 502 (Bad Gateway)"
		case http.StatusServiceUnavailable:
			return FailureCodeHTTP503, "Git remote returned HTTP 503 (Service Unavailable)"
		case http.StatusGatewayTimeout:
			return FailureCodeHTTP504, "Git remote returned HTTP 504 (Gateway Timeout)"
		}
	}
	return defaultFailureCode(category), failureDiagnostic(category)
}

func isTLSError(err error) bool {
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalidCertificate x509.CertificateInvalidError
	var recordHeader tls.RecordHeaderError
	var alert tls.AlertError
	if gitErrorAs(err, &unknownAuthority) || gitErrorAs(err, &hostname) ||
		gitErrorAs(err, &invalidCertificate) || gitErrorAs(err, &recordHeader) || gitErrorAs(err, &alert) {
		return true
	}
	// crypto/tls uses an unexported alert type for TCP, wrapped in net.OpError.
	// Limit the textual check to that wrapper and retain only our fixed diagnostic.
	var operation *net.OpError
	if !gitErrorAs(err, &operation) || operation.Err == nil {
		return false
	}
	return (operation.Op == "remote error" || operation.Op == "local error") &&
		strings.HasPrefix(operation.Err.Error(), "tls: ")
}

func defaultFailureCode(category FailureCategory) FailureCode {
	switch category {
	case FailureAuthentication:
		return FailureCodeAuthentication
	case FailureAccessDenied:
		return FailureCodeAccessDenied
	case FailureRepositoryNotFound:
		return FailureCodeRepositoryNotFound
	case FailureNetwork:
		return FailureCodeNetworkUnavailable
	case FailureTLS:
		return FailureCodeTLS
	case FailureSSHHostVerification:
		return FailureCodeSSHHostVerification
	case FailureOther:
		return FailureCodePullFailed
	default:
		return FailureCodePullFailed
	}
}

func failureDiagnostic(category FailureCategory) string {
	switch category {
	case FailureAuthentication:
		return "Git repository authentication failed"
	case FailureAccessDenied:
		return "Access to Git repository was denied"
	case FailureRepositoryNotFound:
		return "Git repository was not found"
	case FailureNetwork:
		return "Git repository is temporarily unreachable"
	case FailureTLS:
		return "Git repository TLS connection failed"
	case FailureSSHHostVerification:
		return "SSH host verification failed"
	case FailureOther:
		return "Git pull failed"
	default:
		return "Git pull failed"
	}
}

// RepositoryIdentifier returns a stable credential-free repository identity.
func RepositoryIdentifier(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "repository-unknown"
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		if hasURLSchemePrefix(raw) {
			return opaqueRepositoryIdentifier(raw)
		}
		if host, path, ok := splitSCPRemote(raw); ok {
			return canonicalHostPath(host, path)
		}
		return opaqueRepositoryIdentifier(raw)
	}
	if parsed.Scheme != "" {
		return repositoryURLIdentifier(raw, parsed)
	}
	if host, path, ok := splitSCPRemote(raw); ok {
		return canonicalHostPath(host, path)
	}
	if absolute, absoluteErr := filepath.Abs(raw); absoluteErr == nil {
		return filepath.Clean(absolute)
	}
	return filepath.Clean(raw)
}

func repositoryURLIdentifier(raw string, parsed *url.URL) string {
	if parsed.Opaque != "" {
		return opaqueRepositoryIdentifier(raw)
	}
	if parsed.Scheme == "file" {
		if parsed.Path == "" {
			return opaqueRepositoryIdentifier(raw)
		}
		return filepath.Clean(parsed.Path)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return opaqueRepositoryIdentifier(raw)
	}
	if parsed.Port() != "" {
		host += ":" + parsed.Port()
	}
	return canonicalHostPath(host, parsed.Path)
}

func opaqueRepositoryIdentifier(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return "repository-" + hex.EncodeToString(digest[:8])
}

func hasURLSchemePrefix(raw string) bool {
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 || raw[0] < 'A' || raw[0] > 'Z' && (raw[0] < 'a' || raw[0] > 'z') {
		return false
	}
	for _, character := range raw[1:colon] {
		if character >= 'A' && character <= 'Z' || character >= 'a' && character <= 'z' ||
			character >= '0' && character <= '9' || strings.ContainsRune("+-.", character) {
			continue
		}
		return false
	}
	return true
}

func splitSCPRemote(raw string) (string, string, bool) {
	if strings.Contains(raw, "://") {
		return "", "", false
	}
	colon := strings.IndexByte(raw, ':')
	if colon <= 0 || strings.Contains(raw[:colon], "/") {
		return "", "", false
	}
	host := raw[:colon]
	if at := strings.LastIndexByte(host, '@'); at >= 0 {
		host = host[at+1:]
	}
	path := raw[colon+1:]
	if unsafe := strings.IndexAny(path, "?#"); unsafe >= 0 {
		path = path[:unsafe]
	}
	return strings.ToLower(host), path, host != "" && path != ""
}

func canonicalHostPath(host, path string) string {
	path = strings.TrimSuffix(strings.Trim(strings.ReplaceAll(path, "\\", "/"), "/"), ".git")
	if host == "" {
		return path
	}
	if path == "" {
		return host
	}
	return host + "/" + path
}

func isSSHRemote(repository string) bool {
	if _, _, ok := splitSCPRemote(repository); ok {
		return true
	}
	parsed, err := url.Parse(repository)
	return err == nil && parsed.Scheme == "ssh"
}

// IsCommitNotFound reports whether commit hash does not exist in repository.
func IsCommitNotFound(err error) bool {
	return errors.Is(err, plumbing.ErrObjectNotFound)
}
