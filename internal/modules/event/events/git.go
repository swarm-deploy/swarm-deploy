package events

// GitFailureCategory identifies a stable class of Git failure.
type GitFailureCategory string

const (
	GitFailureAuthentication      GitFailureCategory = "authentication"
	GitFailureAccessDenied        GitFailureCategory = "access_denied"
	GitFailureRepositoryNotFound  GitFailureCategory = "repository_not_found"
	GitFailureNetwork             GitFailureCategory = "network"
	GitFailureTLS                 GitFailureCategory = "tls"
	GitFailureSSHHostVerification GitFailureCategory = "ssh_host_verification"
	GitFailureOther               GitFailureCategory = "other"
)

// GitFailureCode identifies a safe, actionable Git pull failure reason.
type GitFailureCode string

const (
	GitFailureCodeAuthentication      GitFailureCode = "git_authentication_failed"
	GitFailureCodeAccessDenied        GitFailureCode = "git_access_denied"
	GitFailureCodeRepositoryNotFound  GitFailureCode = "git_repository_not_found"
	GitFailureCodeDNS                 GitFailureCode = "git_dns_failed"
	GitFailureCodeTimeout             GitFailureCode = "git_timeout"
	GitFailureCodeConnectionRefused   GitFailureCode = "git_connection_refused"
	GitFailureCodeConnectionReset     GitFailureCode = "git_connection_reset"
	GitFailureCodeHostUnreachable     GitFailureCode = "git_host_unreachable"
	GitFailureCodeNetworkUnreachable  GitFailureCode = "git_network_unreachable"
	GitFailureCodeNetworkUnavailable  GitFailureCode = "git_network_unavailable"
	GitFailureCodeTLS                 GitFailureCode = "git_tls_failed"
	GitFailureCodeHTTP408             GitFailureCode = "git_http_408"
	GitFailureCodeHTTP429             GitFailureCode = "git_http_429"
	GitFailureCodeHTTP500             GitFailureCode = "git_http_500"
	GitFailureCodeHTTP502             GitFailureCode = "git_http_502"
	GitFailureCodeHTTP503             GitFailureCode = "git_http_503"
	GitFailureCodeHTTP504             GitFailureCode = "git_http_504"
	GitFailureCodeUnexpectedEOF       GitFailureCode = "git_unexpected_eof"
	GitFailureCodeReferenceNotFound   GitFailureCode = "git_reference_not_found"
	GitFailureCodeSSHHostVerification GitFailureCode = "git_ssh_host_verification_failed"
	GitFailureCodeLocalRepositoryOpen GitFailureCode = "git_local_repository_open_failed"
	GitFailureCodeLocalWorktreeOpen   GitFailureCode = "git_local_worktree_open_failed"
	GitFailureCodeLocalHeadRead       GitFailureCode = "git_local_head_read_failed"
	GitFailureCodeLocalIndexRead      GitFailureCode = "git_local_index_read_failed"
	GitFailureCodeRepositoryLock      GitFailureCode = "git_repository_lock_timeout"
	GitFailureCodeOriginMissing       GitFailureCode = "git_origin_missing"
	GitFailureCodeOriginMismatch      GitFailureCode = "git_origin_mismatch"
	GitFailureCodePullFailed          GitFailureCode = "git_pull_failed"
)

// GitPullFailed is an internal durable observation of a failed Git pull attempt.
type GitPullFailed struct {
	// Repository is the credential-free repository identifier.
	Repository string
	// Category is the stable failure classification.
	Category GitFailureCategory
	// Code is the safe, actionable failure reason.
	Code GitFailureCode
	// Description is a sanitized diagnostic safe for persistence and notification.
	Description string
	// TriggerReason identifies the source of the pull attempt, when known.
	TriggerReason string
}

func (*GitPullFailed) Type() Type                 { return TypeGitPullFailed }
func (*GitPullFailed) Message() string            { return "Git pull failed" }
func (*GitPullFailed) Details() map[string]string { return nil }

// GitPullSucceeded is an internal durable recovery transition after a failed pull.
type GitPullSucceeded struct {
	// Repository is the credential-free repository identifier.
	Repository string
	// TriggerReason identifies the source of the successful pull attempt, when known.
	TriggerReason string
}

func (*GitPullSucceeded) Type() Type                 { return TypeGitPullSucceeded }
func (*GitPullSucceeded) Message() string            { return "Git repository access recovered" }
func (*GitPullSucceeded) Details() map[string]string { return nil }
