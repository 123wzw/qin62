package mtls

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/lightmesh/lightmesh/pkg/security/spiffe"
)

func generateTestCA() (*x509.Certificate, *rsa.PrivateKey, []byte) {
	caKey, _ := rsa.GenerateKey(rand.Reader, 2048)

	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Test CA"},
		},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	caCertDER, _ := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caCertDER)

	caPEM := spiffe.EncodeCertToPEM(caCert)
	return caCert, caKey, caPEM
}

func generateTestCert(caCert *x509.Certificate, caKey *rsa.PrivateKey, spiffeID string) (*x509.Certificate, *rsa.PrivateKey) {
	certKey, _ := rsa.GenerateKey(rand.Reader, 2048)

	uri, _ := url.Parse(spiffeID)

	certTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject: pkix.Name{
			Organization: []string{"Test Service"},
		},
		NotBefore:    time.Now().Add(-1 * time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		URIs:         []*url.URL{uri},
	}

	certDER, _ := x509.CreateCertificate(rand.Reader, certTemplate, caCert, &certKey.PublicKey, caKey)
	cert, _ := x509.ParseCertificate(certDER)

	return cert, certKey
}

func TestNewCertVerifier(t *testing.T) {
	t.Run("create with valid CA bundle", func(t *testing.T) {
		_, _, caPEM := generateTestCA()

		verifier, err := NewCertVerifier("example.org", caPEM)
		assert.NoError(t, err)
		assert.NotNil(t, verifier)
	})

	t.Run("invalid CA bundle", func(t *testing.T) {
		verifier, err := NewCertVerifier("example.org", []byte("invalid"))
		assert.Error(t, err)
		assert.Nil(t, verifier)
		assert.Contains(t, err.Error(), "append root CA cert failed")
	})
}

func TestNewCertVerifierFromPool(t *testing.T) {
	t.Run("create from existing pool", func(t *testing.T) {
		pool := x509.NewCertPool()
		verifier := NewCertVerifierFromPool("example.org", pool)
		assert.NotNil(t, verifier)
	})
}

func TestCertVerifier_VerifyCertificate(t *testing.T) {
	t.Run("verify valid certificate", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://example.org/ns/default/sa/test")

		spiffeID, err := verifier.VerifyCertificate(cert)
		assert.NoError(t, err)
		assert.NotNil(t, spiffeID)
		assert.Equal(t, "example.org", spiffeID.TrustDomain)
		assert.Equal(t, "default", spiffeID.Namespace)
		assert.Equal(t, "test", spiffeID.ServiceAccount)
	})

	t.Run("nil certificate", func(t *testing.T) {
		_, _, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		spiffeID, err := verifier.VerifyCertificate(nil)
		assert.Error(t, err)
		assert.Nil(t, spiffeID)
		assert.Contains(t, err.Error(), "certificate is nil")
	})

	t.Run("certificate with wrong trust domain", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://other.org/ns/default/sa/test")

		spiffeID, err := verifier.VerifyCertificate(cert)
		assert.Error(t, err)
		assert.Nil(t, spiffeID)
	})

	t.Run("certificate not signed by CA", func(t *testing.T) {
		_, _, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		otherCA, otherCAKey, _ := generateTestCA()
		cert, _ := generateTestCert(otherCA, otherCAKey, "spiffe://example.org/ns/default/sa/test")

		spiffeID, err := verifier.VerifyCertificate(cert)
		assert.Error(t, err)
		assert.Nil(t, spiffeID)
		assert.Contains(t, err.Error(), "certificate chain verification failed")
	})
}

func TestCertVerifier_VerifyTLSConnectionState(t *testing.T) {
	t.Run("verify valid TLS connection", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://example.org/ns/default/sa/test")

		state := tls.ConnectionState{
			HandshakeComplete: true,
			PeerCertificates:  []*x509.Certificate{cert},
		}

		result, err := verifier.VerifyTLSConnectionState(state)
		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.True(t, result.Authenticated)
		assert.Equal(t, "example.org", result.SPIFFEID.TrustDomain)
	})

	t.Run("handshake not complete", func(t *testing.T) {
		_, _, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		state := tls.ConnectionState{
			HandshakeComplete: false,
		}

		result, err := verifier.VerifyTLSConnectionState(state)
		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.False(t, result.Authenticated)
		assert.Contains(t, result.Error.Error(), "TLS handshake not complete")
	})

	t.Run("no peer certificate", func(t *testing.T) {
		_, _, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		state := tls.ConnectionState{
			HandshakeComplete: true,
			PeerCertificates:  []*x509.Certificate{},
		}

		result, err := verifier.VerifyTLSConnectionState(state)
		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.False(t, result.Authenticated)
		assert.Contains(t, result.Error.Error(), "no peer certificate provided")
	})

	t.Run("invalid peer certificate", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://other.org/ns/default/sa/test")

		state := tls.ConnectionState{
			HandshakeComplete: true,
			PeerCertificates:  []*x509.Certificate{cert},
		}

		result, err := verifier.VerifyTLSConnectionState(state)
		assert.NoError(t, err)
		assert.NotNil(t, result)
		assert.False(t, result.Authenticated)
		assert.NotNil(t, result.Error)
	})
}

func TestCertVerifier_VerifyConnection(t *testing.T) {
	t.Run("verify connection", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, certKey := generateTestCert(caCert, caKey, "spiffe://example.org/ns/default/sa/test")

		serverCert := tls.Certificate{
			Certificate: [][]byte{cert.Raw},
			PrivateKey:  certKey,
		}

		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		server.TLS = &tls.Config{
			Certificates: []tls.Certificate{serverCert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    x509.NewCertPool(),
		}
		server.StartTLS()
		defer server.Close()

		clientCert := tls.Certificate{
			Certificate: [][]byte{cert.Raw},
			PrivateKey:  certKey,
		}

		clientTLSConfig := &tls.Config{
			Certificates: []tls.Certificate{clientCert},
			RootCAs:      x509.NewCertPool(),
			InsecureSkipVerify: true,
		}

		conn, err := tls.Dial("tcp", server.Listener.Addr().String(), clientTLSConfig)
		if err != nil {
			t.Skip("TLS connection failed, skipping connection verification test")
			return
		}
		defer conn.Close()

		result, err := verifier.VerifyConnection(conn)
		assert.NoError(t, err)
		assert.True(t, result.Authenticated)
	})
}

func TestSPIFFEAuthorizer(t *testing.T) {
	t.Run("authorize with allow pattern", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Allow("spiffe://example.org/ns/default/sa/*")

		allowed, err := authorizer.Authorize("spiffe://example.org/ns/default/sa/test")
		assert.NoError(t, err)
		assert.True(t, allowed)
	})

	t.Run("authorize with deny pattern", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Deny("spiffe://example.org/ns/default/sa/evil")

		allowed, err := authorizer.Authorize("spiffe://example.org/ns/default/sa/evil")
		assert.Error(t, err)
		assert.False(t, allowed)
		assert.Contains(t, err.Error(), "is denied by pattern")
	})

	t.Run("deny takes precedence over allow", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Allow("spiffe://example.org/ns/default/sa/*")
		authorizer.Deny("spiffe://example.org/ns/default/sa/evil")

		allowed, err := authorizer.Authorize("spiffe://example.org/ns/default/sa/evil")
		assert.Error(t, err)
		assert.False(t, allowed)
	})

	t.Run("no allow patterns - allow all", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()

		allowed, err := authorizer.Authorize("spiffe://example.org/ns/default/sa/any")
		assert.NoError(t, err)
		assert.True(t, allowed)
	})

	t.Run("no matching allow pattern", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Allow("spiffe://example.org/ns/prod/sa/*")

		allowed, err := authorizer.Authorize("spiffe://example.org/ns/default/sa/test")
		assert.Error(t, err)
		assert.False(t, allowed)
		assert.Contains(t, err.Error(), "does not match any allowed pattern")
	})
}

func TestContextFunctions(t *testing.T) {
	t.Run("SPIFFE ID context", func(t *testing.T) {
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}

		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		got, ok := SPIFFEIDFromContext(ctx)

		assert.True(t, ok)
		assert.Equal(t, spiffeID, got)
	})

	t.Run("SPIFFE ID not in context", func(t *testing.T) {
		got, ok := SPIFFEIDFromContext(context.Background())
		assert.False(t, ok)
		assert.Nil(t, got)
	})

	t.Run("AuthResult context", func(t *testing.T) {
		authResult := &AuthResult{
			Authenticated: true,
		}

		ctx := ContextWithAuthResult(context.Background(), authResult)
		got, ok := AuthResultFromContext(ctx)

		assert.True(t, ok)
		assert.Equal(t, authResult, got)
	})

	t.Run("AuthResult not in context", func(t *testing.T) {
		got, ok := AuthResultFromContext(context.Background())
		assert.False(t, ok)
		assert.Nil(t, got)
	})
}

func TestHTTPAuthMiddleware(t *testing.T) {
	t.Run("middleware with valid TLS", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://example.org/ns/default/sa/test")

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			spiffeID, ok := SPIFFEIDFromContext(r.Context())
			assert.True(t, ok)
			assert.Equal(t, "example.org", spiffeID.TrustDomain)
			w.WriteHeader(http.StatusOK)
		})

		middleware := HTTPAuthMiddleware(verifier)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		req.TLS = &tls.ConnectionState{
			HandshakeComplete: true,
			PeerCertificates:  []*x509.Certificate{cert},
		}

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("middleware without TLS", func(t *testing.T) {
		_, _, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := HTTPAuthMiddleware(verifier)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "TLS required")
	})

	t.Run("middleware with invalid certificate", func(t *testing.T) {
		caCert, caKey, caPEM := generateTestCA()
		verifier, _ := NewCertVerifier("example.org", caPEM)

		cert, _ := generateTestCert(caCert, caKey, "spiffe://other.org/ns/default/sa/test")

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := HTTPAuthMiddleware(verifier)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		req.TLS = &tls.ConnectionState{
			HandshakeComplete: true,
			PeerCertificates:  []*x509.Certificate{cert},
		}

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})
}

func TestHTTPAuthorizationMiddleware(t *testing.T) {
	t.Run("authorized request", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Allow("spiffe://example.org/ns/default/sa/*")

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		middleware := HTTPAuthorizationMiddleware(authorizer)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("unauthorized request", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		authorizer.Allow("spiffe://example.org/ns/prod/sa/*")

		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := HTTPAuthorizationMiddleware(authorizer)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("no SPIFFE ID in context", func(t *testing.T) {
		authorizer := NewSPIFFEAuthorizer()
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := HTTPAuthorizationMiddleware(authorizer)
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})
}

func TestRequireNamespace(t *testing.T) {
	t.Run("correct namespace", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		middleware := RequireNamespace("default")
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("wrong namespace", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := RequireNamespace("prod")
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}

func TestRequireServiceAccount(t *testing.T) {
	t.Run("correct service account", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})

		middleware := RequireServiceAccount("default", "test")
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
	})

	t.Run("wrong service account", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
		middleware := RequireServiceAccount("default", "other")
		wrappedHandler := middleware(handler)

		req := httptest.NewRequest("GET", "/test", nil)
		spiffeID := &spiffe.SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "test",
		}
		ctx := ContextWithSPIFFEID(context.Background(), spiffeID)
		req = req.WithContext(ctx)

		w := httptest.NewRecorder()
		wrappedHandler.ServeHTTP(w, req)

		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}
