package mtls

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"

	"github.com/lightmesh/lightmesh/pkg/security/spiffe"
)

type AuthResult struct {
	Authenticated bool
	SPIFFEID      *spiffe.SPIFFEID
	Certificate   *x509.Certificate
	Error         error
}

type CertVerifier struct {
	trustDomain string
	rootCAs     *x509.CertPool
	intermediates *x509.CertPool
}

func NewCertVerifier(trustDomain string, caBundle []byte) (*CertVerifier, error) {
	rootCAs := x509.NewCertPool()
	intermediates := x509.NewCertPool()

	if !rootCAs.AppendCertsFromPEM(caBundle) {
		return nil, fmt.Errorf("append root CA cert failed")
	}
	intermediates.AppendCertsFromPEM(caBundle)

	return &CertVerifier{
		trustDomain:   trustDomain,
		rootCAs:       rootCAs,
		intermediates: intermediates,
	}, nil
}

func NewCertVerifierFromPool(trustDomain string, pool *x509.CertPool) *CertVerifier {
	return &CertVerifier{
		trustDomain:   trustDomain,
		rootCAs:       pool,
		intermediates: pool,
	}
}

func (v *CertVerifier) VerifyCertificate(cert *x509.Certificate) (*spiffe.SPIFFEID, error) {
	if cert == nil {
		return nil, fmt.Errorf("certificate is nil")
	}

	opts := x509.VerifyOptions{
		Roots:         v.rootCAs,
		Intermediates: v.intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}

	chains, err := cert.Verify(opts)
	if err != nil {
		return nil, fmt.Errorf("certificate chain verification failed: %w", err)
	}

	if len(chains) == 0 {
		return nil, fmt.Errorf("no valid certificate chain found")
	}

	return spiffe.ValidateCertSPIFFEID(cert, v.trustDomain)
}

func (v *CertVerifier) VerifyTLSConnectionState(state tls.ConnectionState) (*AuthResult, error) {
	if !state.HandshakeComplete {
		return &AuthResult{
			Authenticated: false,
			Error:         fmt.Errorf("TLS handshake not complete"),
		}, nil
	}

	if len(state.PeerCertificates) == 0 {
		return &AuthResult{
			Authenticated: false,
			Error:         fmt.Errorf("no peer certificate provided"),
		}, nil
	}

	peerCert := state.PeerCertificates[0]

	spiffeID, err := v.VerifyCertificate(peerCert)
	if err != nil {
		return &AuthResult{
			Authenticated: false,
			Certificate:   peerCert,
			Error:         err,
		}, nil
	}

	return &AuthResult{
		Authenticated: true,
		SPIFFEID:      spiffeID,
		Certificate:   peerCert,
	}, nil
}

func (v *CertVerifier) VerifyConnection(conn *tls.Conn) (*AuthResult, error) {
	state := conn.ConnectionState()
	return v.VerifyTLSConnectionState(state)
}

type AuthContextKey string

const (
	SPIFFEIDContextKey AuthContextKey = "spiffe_id"
	AuthResultContextKey AuthContextKey = "auth_result"
)

func ContextWithSPIFFEID(ctx context.Context, spiffeID *spiffe.SPIFFEID) context.Context {
	return context.WithValue(ctx, SPIFFEIDContextKey, spiffeID)
}

func SPIFFEIDFromContext(ctx context.Context) (*spiffe.SPIFFEID, bool) {
	spiffeID, ok := ctx.Value(SPIFFEIDContextKey).(*spiffe.SPIFFEID)
	return spiffeID, ok
}

func ContextWithAuthResult(ctx context.Context, result *AuthResult) context.Context {
	return context.WithValue(ctx, AuthResultContextKey, result)
}

func AuthResultFromContext(ctx context.Context) (*AuthResult, bool) {
	result, ok := ctx.Value(AuthResultContextKey).(*AuthResult)
	return result, ok
}

func HTTPAuthMiddleware(verifier *CertVerifier) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.TLS == nil {
				http.Error(w, "TLS required", http.StatusBadRequest)
				return
			}

			result, err := verifier.VerifyTLSConnectionState(*r.TLS)
			if err != nil {
				http.Error(w, fmt.Sprintf("Certificate verification failed: %v", err),
					http.StatusUnauthorized)
				return
			}

			if !result.Authenticated {
				http.Error(w, fmt.Sprintf("Authentication failed: %v", result.Error),
					http.StatusUnauthorized)
				return
			}

			ctx := r.Context()
			ctx = ContextWithSPIFFEID(ctx, result.SPIFFEID)
			ctx = ContextWithAuthResult(ctx, result)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type SPIFFEAuthorizer struct {
	allowedPatterns []string
	deniedPatterns  []string
}

func NewSPIFFEAuthorizer() *SPIFFEAuthorizer {
	return &SPIFFEAuthorizer{}
}

func (a *SPIFFEAuthorizer) Allow(pattern string) {
	a.allowedPatterns = append(a.allowedPatterns, pattern)
}

func (a *SPIFFEAuthorizer) Deny(pattern string) {
	a.deniedPatterns = append(a.deniedPatterns, pattern)
}

func (a *SPIFFEAuthorizer) Authorize(spiffeID string) (bool, error) {
	for _, pattern := range a.deniedPatterns {
		match, err := spiffe.MatchSPIFFEID(pattern, spiffeID)
		if err != nil {
			return false, err
		}
		if match {
			return false, fmt.Errorf("SPIFFE ID %s is denied by pattern %s", spiffeID, pattern)
		}
	}

	if len(a.allowedPatterns) == 0 {
		return true, nil
	}

	for _, pattern := range a.allowedPatterns {
		match, err := spiffe.MatchSPIFFEID(pattern, spiffeID)
		if err != nil {
			return false, err
		}
		if match {
			return true, nil
		}
	}

	return false, fmt.Errorf("SPIFFE ID %s does not match any allowed pattern", spiffeID)
}

func HTTPAuthorizationMiddleware(authorizer *SPIFFEAuthorizer) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			spiffeID, ok := SPIFFEIDFromContext(r.Context())
			if !ok {
				http.Error(w, "No SPIFFE ID in context", http.StatusUnauthorized)
				return
			}

			allowed, err := authorizer.Authorize(spiffeID.String())
			if err != nil {
				http.Error(w, fmt.Sprintf("Authorization failed: %v", err),
					http.StatusForbidden)
				return
			}

			if !allowed {
				http.Error(w, "Access denied", http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func RequireNamespace(namespace string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			spiffeID, ok := SPIFFEIDFromContext(r.Context())
			if !ok {
				http.Error(w, "No SPIFFE ID in context", http.StatusUnauthorized)
				return
			}

			if spiffeID.Namespace != namespace {
				http.Error(w, fmt.Sprintf("Access denied: requires namespace %s", namespace),
					http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func RequireServiceAccount(namespace, serviceAccount string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			spiffeID, ok := SPIFFEIDFromContext(r.Context())
			if !ok {
				http.Error(w, "No SPIFFE ID in context", http.StatusUnauthorized)
				return
			}

			if spiffeID.Namespace != namespace || spiffeID.ServiceAccount != serviceAccount {
				http.Error(w, fmt.Sprintf("Access denied: requires service account %s/%s",
					namespace, serviceAccount), http.StatusForbidden)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
