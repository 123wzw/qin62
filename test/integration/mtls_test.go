//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	securitymtls "d:/标注项目/hbiaozhu/0601/qin62/pkg/security/mtls"
	securityspiffe "d:/标注项目/hbiaozhu/0601/qin62/pkg/security/spiffe"
	"d:/标注项目/hbiaozhu/0601/qin62/test/testutils"
)

type TestCert struct {
	CertPEM []byte
	KeyPEM  []byte
	Cert    *x509.Certificate
}

type mTLSServer struct {
	server      *http.Server
	port        int
	certFile    string
	keyFile     string
	caCertFile  string
	tlsConfig   *tls.Config
	trustDomain string
}

func generateCA(trustDomain string) (*TestCert, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			Organization: []string{"Test CA"},
			CommonName:   fmt.Sprintf("test-ca.%s", trustDomain),
		},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}

	return &TestCert{
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
		Cert:    cert,
	}, nil
}

func generateLeafCert(ca *TestCert, spiffeID string, dnsNames []string) (*TestCert, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}

	spiffeURIs, err := securityspiffe.ParseSPIFFEID(spiffeID)
	if err != nil {
		return nil, err
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject: pkix.Name{
			Organization: []string{"Test Service"},
			CommonName:   spiffeID,
		},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		DNSNames:     dnsNames,
		URIs:         []*url.URL{spiffeURIs},
	}

	caCert, err := x509.ParseCertificate(pem.Decode(ca.CertPEM).Bytes)
	if err != nil {
		return nil, err
	}

	caKey, err := x509.ParsePKCS1PrivateKey(pem.Decode(ca.KeyPEM).Bytes)
	if err != nil {
		return nil, err
	}

	certDER, err := x509.CreateCertificate(rand.Reader, template, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})

	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, err
	}

	return &TestCert{
		CertPEM: certPEM,
		KeyPEM:  keyPEM,
		Cert:    cert,
	}, nil
}

func NewMTLSServer(t *testing.T, trustDomain, spiffeID string, handler http.Handler) (*mTLSServer, error) {
	tmpDir := t.TempDir()

	caCert, err := generateCA(trustDomain)
	if err != nil {
		return nil, err
	}

	serverCert, err := generateLeafCert(caCert, spiffeID, []string{"localhost", "127.0.0.1"})
	if err != nil {
		return nil, err
	}

	caCertFile := filepath.Join(tmpDir, "ca.crt")
	certFile := filepath.Join(tmpDir, "server.crt")
	keyFile := filepath.Join(tmpDir, "server.key")

	require.NoError(t, os.WriteFile(caCertFile, caCert.CertPEM, 0644))
	require.NoError(t, os.WriteFile(certFile, serverCert.CertPEM, 0644))
	require.NoError(t, os.WriteFile(keyFile, serverCert.KeyPEM, 0600))

	caCertPool := x509.NewCertPool()
	require.True(t, caCertPool.AppendCertsFromPEM(caCert.CertPEM))

	port, err := testutils.GetFreePort()
	require.NoError(t, err)

	tlsConfig := &tls.Config{
		ClientCAs:        caCertPool,
		ClientAuth:       tls.RequireAndVerifyClientCert,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return nil, err
			}
			return &cert, nil
		},
		VerifyPeerCertificate: func(rawCerts [][]byte, verifiedChains [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return fmt.Errorf("no client certificate provided")
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return err
			}
			if len(cert.URIs) == 0 {
				return fmt.Errorf("no SPIFFE ID in certificate")
			}
			spiffeID := cert.URIs[0].String()
			if !securityspiffe.IsValidSPIFFEID(spiffeID) {
				return fmt.Errorf("invalid SPIFFE ID: %s", spiffeID)
			}
			return nil
		},
	}

	server := &http.Server{
		Addr:      fmt.Sprintf(":%d", port),
		Handler:   handler,
		TLSConfig: tlsConfig,
	}

	go server.ListenAndServeTLS("", "")

	return &mTLSServer{
		server:      server,
		port:        port,
		certFile:    certFile,
		keyFile:     keyFile,
		caCertFile:  caCertFile,
		tlsConfig:   tlsConfig,
		trustDomain: trustDomain,
	}, nil
}

func (s *mTLSServer) URL() string {
	return fmt.Sprintf("https://127.0.0.1:%d", s.port)
}

func (s *mTLSServer) Shutdown(ctx context.Context) error {
	return s.server.Shutdown(ctx)
}

func TestMTLS_Communication(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	trustDomain := "example.com"

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) > 0 {
			cert := r.TLS.PeerCertificates[0]
			if len(cert.URIs) > 0 {
				w.Header().Set("X-Client-SPIFFE-ID", cert.URIs[0].String())
			}
		}
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]string{
			"status": "ok",
		})
	})

	serverSPIFFEID := fmt.Sprintf("spiffe://%s/ns/default/sa/server", trustDomain)
	server, err := NewMTLSServer(t, trustDomain, serverSPIFFEID, handler)
	require.NoError(t, err)
	defer server.Shutdown(ctx)

	t.Logf("mTLS server running at %s", server.URL())
	t.Logf("Server SPIFFE ID: %s", serverSPIFFEID)

	time.Sleep(1 * time.Second)

	ca, err := generateCA(trustDomain)
	require.NoError(t, err)

	t.Run("valid client certificate", func(t *testing.T) {
		clientSPIFFEID := fmt.Sprintf("spiffe://%s/ns/default/sa/client", trustDomain)
		clientCert, err := generateLeafCert(ca, clientSPIFFEID, []string{"localhost"})
		require.NoError(t, err)

		clientTLSCert, err := tls.X509KeyPair(clientCert.CertPEM, clientCert.KeyPEM)
		require.NoError(t, err)

		caCertPool := x509.NewCertPool()
		require.True(t, caCertPool.AppendCertsFromPEM(ca.CertPEM))

		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{clientTLSCert},
					RootCAs:        caCertPool,
					InsecureSkipVerify: true,
				},
			},
		}

		resp, err := client.Get(server.URL() + "/")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, clientSPIFFEID, resp.Header.Get("X-Client-SPIFFE-ID"))

		var result map[string]string
		json.NewDecoder(resp.Body).Decode(&result)
		assert.Equal(t, "ok", result["status"])
	})

	t.Run("no client certificate rejected", func(t *testing.T) {
		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					InsecureSkipVerify: true,
				},
			},
		}

		_, err := client.Get(server.URL() + "/")
		assert.Error(t, err)
		t.Logf("Expected error (no client cert): %v", err)
	})

	t.Run("invalid client certificate rejected", func(t *testing.T) {
		wrongCA, err := generateCA("other-domain.com")
		require.NoError(t, err)

		clientCert, err := generateLeafCert(wrongCA, "spiffe://other-domain.com/ns/default/sa/client", []string{"localhost"})
		require.NoError(t, err)

		clientTLSCert, err := tls.X509KeyPair(clientCert.CertPEM, clientCert.KeyPEM)
		require.NoError(t, err)

		caCertPool := x509.NewCertPool()
		require.True(t, caCertPool.AppendCertsFromPEM(wrongCA.CertPEM))

		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{clientTLSCert},
					RootCAs:        caCertPool,
					InsecureSkipVerify: true,
				},
			},
		}

		_, err = client.Get(server.URL() + "/")
		assert.Error(t, err)
		t.Logf("Expected error (wrong CA): %v", err)
	})

	t.Run("SPIFFE ID authorization", func(t *testing.T) {
		clientSPIFFEID := fmt.Sprintf("spiffe://%s/ns/default/sa/authorized-client", trustDomain)
		clientCert, err := generateLeafCert(ca, clientSPIFFEID, []string{"localhost"})
		require.NoError(t, err)

		clientTLSCert, err := tls.X509KeyPair(clientCert.CertPEM, clientCert.KeyPEM)
		require.NoError(t, err)

		caCertPool := x509.NewCertPool()
		require.True(t, caCertPool.AppendCertsFromPEM(ca.CertPEM))

		authorizer := securitymtls.NewSPIFFEAuthorizer(
			[]string{fmt.Sprintf("spiffe://%s/ns/default/sa/*", trustDomain)},
		)

		authorizedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := authorizer.Authorize(r.Context(), r); err != nil {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			handler.ServeHTTP(w, r)
		})

		authServer, err := NewMTLSServer(t, trustDomain, serverSPIFFEID, authorizedHandler)
		require.NoError(t, err)
		defer authServer.Shutdown(ctx)

		time.Sleep(500 * time.Millisecond)

		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{clientTLSCert},
					RootCAs:        caCertPool,
					InsecureSkipVerify: true,
				},
			},
		}

		resp, err := client.Get(authServer.URL() + "/")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("unauthorized SPIFFE ID rejected", func(t *testing.T) {
		unauthSPIFFEID := fmt.Sprintf("spiffe://%s/ns/other/sa/client", trustDomain)
		unauthCert, err := generateLeafCert(ca, unauthSPIFFEID, []string{"localhost"})
		require.NoError(t, err)

		clientTLSCert, err := tls.X509KeyPair(unauthCert.CertPEM, unauthCert.KeyPEM)
		require.NoError(t, err)

		caCertPool := x509.NewCertPool()
		require.True(t, caCertPool.AppendCertsFromPEM(ca.CertPEM))

		authorizer := securitymtls.NewSPIFFEAuthorizer(
			[]string{fmt.Sprintf("spiffe://%s/ns/default/sa/*", trustDomain)},
		)

		unauthorizedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := authorizer.Authorize(r.Context(), r); err != nil {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
				return
			}
			handler.ServeHTTP(w, r)
		})

		unauthServer, err := NewMTLSServer(t, trustDomain, serverSPIFFEID, unauthorizedHandler)
		require.NoError(t, err)
		defer unauthServer.Shutdown(ctx)

		time.Sleep(500 * time.Millisecond)

		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{clientTLSCert},
					RootCAs:        caCertPool,
					InsecureSkipVerify: true,
				},
			},
		}

		resp, err := client.Get(unauthServer.URL() + "/")
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	})

	t.Run("concurrent mTLS requests", func(t *testing.T) {
		clientSPIFFEID := fmt.Sprintf("spiffe://%s/ns/default/sa/concurrent-client", trustDomain)
		clientCert, err := generateLeafCert(ca, clientSPIFFEID, []string{"localhost"})
		require.NoError(t, err)

		clientTLSCert, err := tls.X509KeyPair(clientCert.CertPEM, clientCert.KeyPEM)
		require.NoError(t, err)

		caCertPool := x509.NewCertPool()
		require.True(t, caCertPool.AppendCertsFromPEM(ca.CertPEM))

		client := &http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{
					Certificates: []tls.Certificate{clientTLSCert},
					RootCAs:        caCertPool,
					InsecureSkipVerify: true,
					MaxIdleConns:        20,
					MaxIdleConnsPerHost: 20,
				},
			},
		}

		var wg sync.WaitGroup
		concurrency := 20
		requestsPerWorker := 10
		successCount := int64(0)

		for i := 0; i < concurrency; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < requestsPerWorker; j++ {
					select {
					case <-ctx.Done():
						return
					default:
						resp, err := client.Get(server.URL() + "/")
						if err == nil {
							resp.Body.Close()
							if resp.StatusCode == http.StatusOK {
								atomic.AddInt64(&successCount, 1)
							}
						}
					}
				}
			}()
		}

		wg.Wait()

		expected := concurrency * requestsPerWorker
		assert.Equal(t, int64(expected), successCount)
		t.Logf("Concurrent mTLS: %d/%d requests succeeded", successCount, expected)
	})

	t.Run("certificate expiry validation", func(t *testing.T) {
		clientSPIFFEID := fmt.Sprintf("spiffe://%s/ns/default/sa/expiry-test", trustDomain)
		clientCert, err := generateLeafCert(ca, clientSPIFFEID, []string{"localhost"})
		require.NoError(t, err)

		assert.True(t, time.Now().Before(clientCert.Cert.NotBefore))
		assert.True(t, time.Now().Add(23*time.Hour).Before(clientCert.Cert.NotAfter))
		assert.Equal(t, clientCert.Cert.KeyUsage&x509.KeyUsageDigitalSignature != 0, true)
		assert.Equal(t, clientCert.Cert.KeyUsage&x509.KeyUsageKeyEncipherment != 0, true)
		assert.Len(t, clientCert.Cert.ExtKeyUsage, 2)
	})
}

func TestMTLS_CertificateChain(t *testing.T) {
	trustDomain := "test.com"

	ca, err := generateCA(trustDomain)
	require.NoError(t, err)

	t.Run("CA certificate properties", func(t *testing.T) {
		assert.True(t, ca.Cert.IsCA)
		assert.Equal(t, x509.KeyUsageCertSign|x509.KeyUsageCRLSign|x509.KeyUsageDigitalSignature, ca.Cert.KeyUsage)
		assert.True(t, ca.Cert.BasicConstraintsValid)
		assert.Contains(t, ca.Cert.Subject.CommonName, trustDomain)
	})

	t.Run("leaf certificate properties", func(t *testing.T) {
		spiffeID := fmt.Sprintf("spiffe://%s/ns/default/sa/myservice", trustDomain)
		leafCert, err := generateLeafCert(ca, spiffeID, []string{"myservice.default.svc"})
		require.NoError(t, err)

		assert.False(t, leafCert.Cert.IsCA)
		assert.Equal(t, x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment, leafCert.Cert.KeyUsage)
		assert.Len(t, leafCert.Cert.ExtKeyUsage, 2)
		assert.Contains(t, leafCert.Cert.DNSNames, "myservice.default.svc")
		assert.Len(t, leafCert.Cert.URIs, 1)
		assert.Equal(t, spiffeID, leafCert.Cert.URIs[0].String())
	})

	t.Run("certificate chain verification", func(t *testing.T) {
		spiffeID := fmt.Sprintf("spiffe://%s/ns/default/sa/chain-test", trustDomain)
		leafCert, err := generateLeafCert(ca, spiffeID, []string{"localhost"})
		require.NoError(t, err)

		roots := x509.NewCertPool()
		roots.AddCert(ca.Cert)

		opts := x509.VerifyOptions{
			Roots:         roots,
			CurrentTime:   time.Now(),
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}

		chains, err := leafCert.Cert.Verify(opts)
		require.NoError(t, err)
		assert.NotEmpty(t, chains)
		assert.Len(t, chains, 1)
		assert.Len(t, chains[0], 2)
		assert.Equal(t, leafCert.Cert.Subject.CommonName, chains[0][0].Subject.CommonName)
		assert.Equal(t, ca.Cert.Subject.CommonName, chains[0][1].Subject.CommonName)
	})

	t.Run("expired certificate rejected", func(t *testing.T) {
		spiffeID := fmt.Sprintf("spiffe://%s/ns/default/sa/expired-test", trustDomain)
		leafCert, err := generateLeafCert(ca, spiffeID, []string{"localhost"})
		require.NoError(t, err)

		roots := x509.NewCertPool()
		roots.AddCert(ca.Cert)

		opts := x509.VerifyOptions{
			Roots:       roots,
			CurrentTime:  time.Now().Add(48 * time.Hour),
			KeyUsages:    []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}

		_, err = leafCert.Cert.Verify(opts)
		assert.Error(t, err)
	})
}
