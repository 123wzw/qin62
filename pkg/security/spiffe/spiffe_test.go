package spiffe

import (
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestGenerateSPIFFEID(t *testing.T) {
	t.Run("generate standard SPIFFE ID", func(t *testing.T) {
		id := GenerateSPIFFEID("example.org", "default", "my-service")
		assert.Equal(t, "spiffe://example.org/ns/default/sa/my-service", id)
	})

	t.Run("generate with empty namespace", func(t *testing.T) {
		id := GenerateSPIFFEID("example.org", "", "my-service")
		assert.Equal(t, "spiffe://example.org/ns//sa/my-service", id)
	})
}

func TestGenerateSPIFFEIDWithPath(t *testing.T) {
	t.Run("generate with custom path", func(t *testing.T) {
		id := GenerateSPIFFEIDWithPath("example.org", "/custom/path")
		assert.Equal(t, "spiffe://example.org/custom/path", id)
	})

	t.Run("generate with root path", func(t *testing.T) {
		id := GenerateSPIFFEIDWithPath("example.org", "/")
		assert.Equal(t, "spiffe://example.org/", id)
	})
}

func TestParseSPIFFEID(t *testing.T) {
	t.Run("parse standard SPIFFE ID", func(t *testing.T) {
		id, err := ParseSPIFFEID("spiffe://example.org/ns/default/sa/my-service")
		assert.NoError(t, err)
		assert.Equal(t, "example.org", id.TrustDomain)
		assert.Equal(t, "default", id.Namespace)
		assert.Equal(t, "my-service", id.ServiceAccount)
		assert.Equal(t, "/ns/default/sa/my-service", id.Path)
	})

	t.Run("parse SPIFFE ID with custom path", func(t *testing.T) {
		id, err := ParseSPIFFEID("spiffe://example.org/custom/path")
		assert.NoError(t, err)
		assert.Equal(t, "example.org", id.TrustDomain)
		assert.Equal(t, "/custom/path", id.Path)
		assert.Empty(t, id.Namespace)
		assert.Empty(t, id.ServiceAccount)
	})

	t.Run("missing scheme prefix", func(t *testing.T) {
		id, err := ParseSPIFFEID("example.org/ns/default/sa/my-service")
		assert.Error(t, err)
		assert.Nil(t, id)
		assert.Contains(t, err.Error(), "missing scheme")
	})

	t.Run("invalid scheme", func(t *testing.T) {
		id, err := ParseSPIFFEID("http://example.org/ns/default/sa/my-service")
		assert.Error(t, err)
		assert.Nil(t, id)
		assert.Contains(t, err.Error(), "invalid scheme")
	})

	t.Run("missing trust domain", func(t *testing.T) {
		id, err := ParseSPIFFEID("spiffe:///ns/default/sa/my-service")
		assert.Error(t, err)
		assert.Nil(t, id)
		assert.Contains(t, err.Error(), "missing trust domain")
	})

	t.Run("invalid URL", func(t *testing.T) {
		id, err := ParseSPIFFEID("spiffe://invalid url/ns/default")
		assert.Error(t, err)
		assert.Nil(t, id)
	})
}

func TestValidateSPIFFEID(t *testing.T) {
	t.Run("valid SPIFFE ID", func(t *testing.T) {
		err := ValidateSPIFFEID("spiffe://example.org/ns/default/sa/my-service", "example.org")
		assert.NoError(t, err)
	})

	t.Run("wrong trust domain", func(t *testing.T) {
		err := ValidateSPIFFEID("spiffe://other.org/ns/default/sa/my-service", "example.org")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "invalid trust domain")
	})

	t.Run("missing namespace", func(t *testing.T) {
		err := ValidateSPIFFEID("spiffe://example.org/sa/my-service", "example.org")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing namespace")
	})

	t.Run("missing service account", func(t *testing.T) {
		err := ValidateSPIFFEID("spiffe://example.org/ns/default", "example.org")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "missing service account")
	})

	t.Run("invalid SPIFFE ID format", func(t *testing.T) {
		err := ValidateSPIFFEID("invalid-id", "example.org")
		assert.Error(t, err)
	})
}

func TestExtractSPIFFEIDFromCert(t *testing.T) {
	t.Run("extract from certificate with SPIFFE ID", func(t *testing.T) {
		uri, _ := url.Parse("spiffe://example.org/ns/default/sa/test")
		cert := &x509.Certificate{
			URIs: []*url.URL{uri},
		}

		id, err := ExtractSPIFFEIDFromCert(cert)
		assert.NoError(t, err)
		assert.Equal(t, "spiffe://example.org/ns/default/sa/test", id)
	})

	t.Run("nil certificate", func(t *testing.T) {
		id, err := ExtractSPIFFEIDFromCert(nil)
		assert.Error(t, err)
		assert.Empty(t, id)
		assert.Contains(t, err.Error(), "certificate is nil")
	})

	t.Run("certificate without SPIFFE ID", func(t *testing.T) {
		cert := &x509.Certificate{
			URIs: []*url.URL{},
		}

		id, err := ExtractSPIFFEIDFromCert(cert)
		assert.Error(t, err)
		assert.Empty(t, id)
		assert.Contains(t, err.Error(), "no SPIFFE ID found")
	})

	t.Run("certificate with non-SPIFFE URI", func(t *testing.T) {
		uri, _ := url.Parse("https://example.org")
		cert := &x509.Certificate{
			URIs: []*url.URL{uri},
		}

		id, err := ExtractSPIFFEIDFromCert(cert)
		assert.Error(t, err)
		assert.Empty(t, id)
	})
}

func TestValidateCertSPIFFEID(t *testing.T) {
	t.Run("valid certificate SPIFFE ID", func(t *testing.T) {
		uri, _ := url.Parse("spiffe://example.org/ns/default/sa/test")
		cert := &x509.Certificate{
			URIs: []*url.URL{uri},
		}

		id, err := ValidateCertSPIFFEID(cert, "example.org")
		assert.NoError(t, err)
		assert.NotNil(t, id)
		assert.Equal(t, "example.org", id.TrustDomain)
		assert.Equal(t, "default", id.Namespace)
		assert.Equal(t, "test", id.ServiceAccount)
	})

	t.Run("invalid certificate SPIFFE ID", func(t *testing.T) {
		uri, _ := url.Parse("spiffe://wrong.org/ns/default/sa/test")
		cert := &x509.Certificate{
			URIs: []*url.URL{uri},
		}

		id, err := ValidateCertSPIFFEID(cert, "example.org")
		assert.Error(t, err)
		assert.Nil(t, id)
	})
}

func TestSPIFFEIDString(t *testing.T) {
	t.Run("string with namespace and service account", func(t *testing.T) {
		id := &SPIFFEID{
			TrustDomain:    "example.org",
			Namespace:      "default",
			ServiceAccount: "my-service",
			Path:           "/ns/default/sa/my-service",
		}

		assert.Equal(t, "spiffe://example.org/ns/default/sa/my-service", id.String())
	})

	t.Run("string with custom path", func(t *testing.T) {
		id := &SPIFFEID{
			TrustDomain: "example.org",
			Path:        "/custom/path",
		}

		assert.Equal(t, "spiffe://example.org/custom/path", id.String())
	})
}

func TestSPIFFEIDIsWorkloadID(t *testing.T) {
	t.Run("is workload ID", func(t *testing.T) {
		id := &SPIFFEID{
			Namespace:      "default",
			ServiceAccount: "my-service",
		}
		assert.True(t, id.IsWorkloadID())
	})

	t.Run("is not workload ID - missing namespace", func(t *testing.T) {
		id := &SPIFFEID{
			ServiceAccount: "my-service",
		}
		assert.False(t, id.IsWorkloadID())
	})

	t.Run("is not workload ID - missing service account", func(t *testing.T) {
		id := &SPIFFEID{
			Namespace: "default",
		}
		assert.False(t, id.IsWorkloadID())
	})
}

func TestMatchSPIFFEID(t *testing.T) {
	t.Run("exact match", func(t *testing.T) {
		match, err := MatchSPIFFEID(
			"spiffe://example.org/ns/default/sa/test",
			"spiffe://example.org/ns/default/sa/test",
		)
		assert.NoError(t, err)
		assert.True(t, match)
	})

	t.Run("single level wildcard match", func(t *testing.T) {
		match, err := MatchSPIFFEID(
			"spiffe://example.org/ns/default/sa/*",
			"spiffe://example.org/ns/default/sa/test",
		)
		assert.NoError(t, err)
		assert.True(t, match)
	})

	t.Run("single level wildcard no match with subpath", func(t *testing.T) {
		match, err := MatchSPIFFEID(
			"spiffe://example.org/ns/*",
			"spiffe://example.org/ns/default/sa/test",
		)
		assert.NoError(t, err)
		assert.False(t, match)
	})

	t.Run("multi level wildcard match", func(t *testing.T) {
		match, err := MatchSPIFFEID(
			"spiffe://example.org/ns/**",
			"spiffe://example.org/ns/default/sa/test",
		)
		assert.NoError(t, err)
		assert.True(t, match)
	})

	t.Run("no match", func(t *testing.T) {
		match, err := MatchSPIFFEID(
			"spiffe://example.org/ns/prod/sa/*",
			"spiffe://example.org/ns/default/sa/test",
		)
		assert.NoError(t, err)
		assert.False(t, match)
	})
}

func TestCreateTestCertificate(t *testing.T) {
	t.Run("create certificate with SPIFFE ID", func(t *testing.T) {
		spiffeID := "spiffe://example.org/ns/default/sa/test"
		uri, _ := url.Parse(spiffeID)

		template := &x509.Certificate{
			SerialNumber: big.NewInt(1),
			Subject: pkix.Name{
				Organization: []string{"Test"},
			},
			NotBefore: time.Now(),
			NotAfter:  time.Now().Add(24 * time.Hour),
			URIs:      []*url.URL{uri},
		}

		assert.NotNil(t, template)
		assert.Equal(t, 1, len(template.URIs))
		assert.Equal(t, spiffeID, template.URIs[0].String())
	})
}
