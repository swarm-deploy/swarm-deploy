package authenticator

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"

	"github.com/swarm-deploy/swarm-deploy/internal/config"
	"github.com/swarm-deploy/swarm-deploy/internal/security"
)

type authProxyAuthenticator struct {
	loginHeader    string
	trustedProxies []netip.Prefix
}

func newAuthProxyAuthenticator(cfg config.AuthProxyAuthenticationSpec) (Authenticator, error) {
	loginHeader := strings.TrimSpace(cfg.LoginHeader)
	if loginHeader == "" {
		return nil, errors.New("login header is required")
	}

	return &authProxyAuthenticator{loginHeader: loginHeader, trustedProxies: cfg.TrustedProxies}, nil
}

func (a *authProxyAuthenticator) Authenticate(r *http.Request) (security.User, bool) {
	if !a.trustsProxy(r.RemoteAddr) {
		return security.User{}, false
	}

	login := strings.TrimSpace(r.Header.Get(a.loginHeader))
	if login == "" {
		return security.User{}, false
	}

	return security.User{Name: login}, true
}

func (a *authProxyAuthenticator) trustsProxy(remoteAddr string) bool {
	if len(a.trustedProxies) == 0 {
		return true
	}

	peer, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return false
	}
	addr := peer.Addr().Unmap()
	for _, prefix := range a.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func (*authProxyAuthenticator) Challenge(w http.ResponseWriter) {
	http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
}
