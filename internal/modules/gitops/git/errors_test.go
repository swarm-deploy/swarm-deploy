package git

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"syscall"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"golang.org/x/crypto/ssh/knownhosts"
)

func gitHTTPStatusError(status int) error {
	return &githttp.Err{Response: &http.Response{
		StatusCode: status,
		Request:    &http.Request{URL: &url.URL{Scheme: "https", Host: "git.example.com"}},
	}}
}

func TestClassifyPullError(t *testing.T) {
	testCases := []struct {
		name       string
		err        error
		repository string
		authType   config.GitAuthType
		want       FailureCategory
	}{
		{name: "HTTP authentication", err: transport.ErrAuthenticationRequired, want: FailureAuthentication},
		{name: "HTTP 401", err: gitHTTPStatusError(http.StatusUnauthorized), want: FailureAuthentication},
		{name: "access denied", err: transport.ErrAuthorizationFailed, want: FailureAccessDenied},
		{name: "HTTP 403", err: gitHTTPStatusError(http.StatusForbidden), want: FailureAccessDenied},
		{name: "repository not found", err: transport.ErrRepositoryNotFound, want: FailureRepositoryNotFound},
		{name: "HTTP 404", err: gitHTTPStatusError(http.StatusNotFound), want: FailureRepositoryNotFound},
		{name: "network", err: &net.DNSError{Err: "temporary", Name: "git.example.com", IsTemporary: true}, want: FailureNetwork},
		{name: "SSH host verification", err: &knownhosts.KeyError{}, repository: "git@example.com:team/app.git", want: FailureSSHHostVerification},
		{name: "revoked SSH host key", err: &knownhosts.RevokedError{}, repository: "git@example.com:team/app.git", want: FailureSSHHostVerification},
		{name: "SSH authentication", err: errors.New("ssh: handshake failed: ssh: unable to authenticate"), authType: config.GitAuthTypeSSH, want: FailureAuthentication},
		{name: "SSH access denied", err: &pktline.ErrorLine{Text: "ERROR: Access denied"}, repository: "ssh://git@example.com/team/app.git", want: FailureAccessDenied},
		{name: "other", err: errors.New("unexpected Git error"), want: FailureOther},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ClassifyPullError(testCase.err, testCase.repository, testCase.authType)
			category, diagnostic := PullFailure(err)
			assert.Equal(t, testCase.want, category)
			assert.NotEmpty(t, PullFailureCode(err))
			assert.NotEmpty(t, diagnostic)
			assert.NotContains(t, diagnostic, testCase.err.Error(), "diagnostic must not copy transport errors")
		})
	}
}

func TestClassifyPullErrorRemovesSecrets(t *testing.T) {
	secret := "top-secret-token"
	err := ClassifyPullError(errors.New("request https://robot:"+secret+"@git.example.com/team/app failed"),
		"https://robot:"+secret+"@git.example.com/team/app.git", config.GitAuthTypeHTTP)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.NotContains(t, RepositoryIdentifier("https://robot:"+secret+"@git.example.com/team/app.git"), secret)
	assert.Equal(t, "git.example.com/team/app", RepositoryIdentifier(
		"https://robot:"+secret+"@git.example.com/team/app.git"))
}

func TestClassifyPullErrorKeepsOnlySafeErrorTypes(t *testing.T) {
	const secret = "top-secret-token"
	source := fmt.Errorf("git pull wrapper: %w", errors.New(secret))

	err := ClassifyPullError(source, "https://git.example.com/team/app.git", config.GitAuthTypeHTTP)

	assert.Equal(t, []string{"*fmt.wrapError", "*errors.errorString"}, PullFailureTypes(err))
	assert.NotContains(t, fmt.Sprint(PullFailureTypes(err)), secret)
	assert.Equal(t, PullFailureTypes(err), PullFailureTypes(ClassifyPullError(err, "", config.GitAuthTypeNone)),
		"reclassification must preserve the captured type chain")
}

func TestRepositoryIdentifierMatchesHTTPSAndSSHForms(t *testing.T) {
	assert.Equal(t,
		RepositoryIdentifier("https://git.example.com/team/app.git"),
		RepositoryIdentifier("git@git.example.com:team/app.git"),
	)
}

func TestRepositoryIdentifierMalformedURLIsOpaqueAndStable(t *testing.T) {
	const secret = "top-secret-token"
	for _, remote := range []string{
		"https://robot:" + secret + "%zz@git.example.com/team/app.git",
		"https:robot:" + secret + "@git.example.com/team/app.git",
		"https:robot:" + secret + "%zz@git.example.com/team/app.git",
		"https:/",
	} {
		identifier := RepositoryIdentifier(remote)
		assert.Equal(t, identifier, RepositoryIdentifier(remote))
		assert.Regexp(t, `^repository-[0-9a-f]{16}$`, identifier)
		assert.NotContains(t, identifier, secret)
		assert.NotContains(t, identifier, "robot")
	}
}

func TestSafePullDiagnostic(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		wantCategory FailureCategory
		wantCode     FailureCode
		wantDetail   string
	}{
		{name: "DNS failure", err: &net.DNSError{Err: "secret token", Name: "secret.example", IsTemporary: true},
			wantCategory: FailureNetwork, wantCode: FailureCodeDNS, wantDetail: "Git repository DNS lookup failed"},
		{name: "timeout", err: context.DeadlineExceeded,
			wantCategory: FailureNetwork, wantCode: FailureCodeTimeout, wantDetail: "Git repository connection timed out"},
		{name: "connection refused", err: syscall.ECONNREFUSED,
			wantCategory: FailureNetwork, wantCode: FailureCodeConnectionRefused, wantDetail: "Git repository connection refused"},
		{name: "connection reset", err: syscall.ECONNRESET,
			wantCategory: FailureNetwork, wantCode: FailureCodeConnectionReset, wantDetail: "Git repository connection was reset"},
		{name: "TLS failure", err: tls.RecordHeaderError{},
			wantCategory: FailureTLS, wantCode: FailureCodeTLS, wantDetail: "Git repository TLS connection failed"},
		{name: "ambiguous unexpected EOF", err: io.ErrUnexpectedEOF,
			wantCategory: FailureOther, wantCode: FailureCodePullFailed, wantDetail: "Git pull failed"},
		{name: "transport unexpected EOF", err: &plumbing.UnexpectedError{Err: &url.Error{
			Op: "Get", URL: "https://robot:secret@git.example/repo", Err: io.ErrUnexpectedEOF,
		}},
			wantCategory: FailureNetwork, wantCode: FailureCodeUnexpectedEOF,
			wantDetail: "Git remote closed the connection unexpectedly"},
		{name: "unstructured TLS text", err: errors.New("tls: secret"),
			wantCategory: FailureOther, wantCode: FailureCodePullFailed, wantDetail: "Git pull failed"},
		{name: "missing reference", err: plumbing.ErrReferenceNotFound,
			wantCategory: FailureOther, wantCode: FailureCodeReferenceNotFound,
			wantDetail: "Git reference was not found"},
		{name: "HTTP rate limit", err: gitHTTPStatusError(http.StatusTooManyRequests),
			wantCategory: FailureNetwork, wantCode: FailureCodeHTTP429,
			wantDetail: "Git remote returned HTTP 429 (Too Many Requests)"},
		{name: "HTTP server error", err: gitHTTPStatusError(http.StatusInternalServerError),
			wantCategory: FailureNetwork, wantCode: FailureCodeHTTP500,
			wantDetail: "Git remote returned HTTP 500 (Internal Server Error)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			classified := ClassifyPullError(tc.err, "https://git.example/team/repo", config.GitAuthTypeHTTP)
			category, detail := PullFailure(classified)
			assert.Equal(t, tc.wantCategory, category)
			assert.Equal(t, tc.wantCode, PullFailureCode(classified))
			assert.Equal(t, tc.wantDetail, detail)
			assert.NotContains(t, detail, "secret")
		})
	}
}

func TestClassifyWrappedGitNetworkErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "wrapped refusal", err: fmt.Errorf("transport: %w", &plumbing.UnexpectedError{Err: &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}}), want: "Git repository connection refused"},
		{name: "wrapped timeout", err: &plumbing.UnexpectedError{Err: &net.OpError{Op: "dial", Err: context.DeadlineExceeded}}, want: "Git repository connection timed out"},
		{name: "host unreachable", err: &plumbing.UnexpectedError{Err: syscall.EHOSTUNREACH}, want: "Git repository host unreachable"},
		{name: "network unreachable", err: &plumbing.UnexpectedError{Err: syscall.ENETUNREACH}, want: "Git repository network unreachable"},
		{name: "wrapped DNS", err: &plumbing.UnexpectedError{Err: &net.DNSError{Err: "token=private", Name: "private.example", IsTemporary: true}}, want: "Git repository DNS lookup failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			category, diagnostic := PullFailure(ClassifyPullError(tc.err, "https://git.example/repo", config.GitAuthTypeHTTP))
			assert.Equal(t, FailureNetwork, category)
			assert.Equal(t, tc.want, diagnostic)
			assert.NotContains(t, diagnostic, "private")
		})
	}
}

func TestRemoteAvailability(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name string
		err  error
		want *bool
	}{
		{name: "success", want: &yes},
		{name: "local unclassified", err: errors.New("disk failure")},
		{name: "ambiguous unexpected EOF", err: fmt.Errorf("read index: %w", io.ErrUnexpectedEOF)},
		{name: "transport unexpected EOF", err: &net.OpError{Op: "read", Net: "tcp", Err: io.ErrUnexpectedEOF}, want: &no},
		{name: "local lock timeout", err: &PullError{category: FailureOther, diagnostic: repositoryLockTimeoutDiagnostic}},
		{name: "canceled", err: context.Canceled},
		{name: "invalid local auth", err: errAuthenticationConfiguration},
		{name: "invalid local host config", err: errSSHHostVerification},
		{name: "authentication", err: transport.ErrAuthenticationRequired, want: &no},
		{name: "access denied", err: transport.ErrAuthorizationFailed, want: &no},
		{name: "not found", err: transport.ErrRepositoryNotFound, want: &no},
		{name: "network", err: &net.DNSError{IsNotFound: true}, want: &no},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ClassifyPullError(tc.err, "https://git.example.com/team/app", config.GitAuthTypeNone)
			assert.Equal(t, tc.want, RemoteAvailability(err))
		})
	}
}
