package spiffe

import (
	"crypto/x509"
	"fmt"
	"net/url"
	"strings"
)

const (
	SPIFFEScheme = "spiffe"
	SPIFFEPrefix = "spiffe://"
)

type SPIFFEID struct {
	TrustDomain     string
	Namespace       string
	ServiceAccount  string
	Path            string
}

func GenerateSPIFFEID(trustDomain, namespace, serviceAccount string) string {
	return fmt.Sprintf("%s%s/ns/%s/sa/%s",
		SPIFFEPrefix,
		trustDomain,
		namespace,
		serviceAccount,
	)
}

func GenerateSPIFFEIDWithPath(trustDomain, path string) string {
	return fmt.Sprintf("%s%s%s",
		SPIFFEPrefix,
		trustDomain,
		path,
	)
}

func ParseSPIFFEID(spiffeID string) (*SPIFFEID, error) {
	if !strings.HasPrefix(spiffeID, SPIFFEPrefix) {
		return nil, fmt.Errorf("invalid SPIFFE ID: missing scheme")
	}

	u, err := url.Parse(spiffeID)
	if err != nil {
		return nil, fmt.Errorf("parse SPIFFE ID failed: %w", err)
	}

	if u.Scheme != SPIFFEScheme {
		return nil, fmt.Errorf("invalid SPIFFE ID: invalid scheme %s", u.Scheme)
	}

	if u.Host == "" {
		return nil, fmt.Errorf("invalid SPIFFE ID: missing trust domain")
	}

	id := &SPIFFEID{
		TrustDomain: u.Host,
		Path:        u.Path,
	}

	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	for i := 0; i < len(parts); i++ {
		if parts[i] == "ns" && i+1 < len(parts) {
			id.Namespace = parts[i+1]
		}
		if parts[i] == "sa" && i+1 < len(parts) {
			id.ServiceAccount = parts[i+1]
		}
	}

	return id, nil
}

func ValidateSPIFFEID(spiffeID, expectedTrustDomain string) error {
	id, err := ParseSPIFFEID(spiffeID)
	if err != nil {
		return err
	}

	if id.TrustDomain != expectedTrustDomain {
		return fmt.Errorf("invalid trust domain: expected %s, got %s",
			expectedTrustDomain, id.TrustDomain)
	}

	if id.Namespace == "" {
		return fmt.Errorf("missing namespace in SPIFFE ID")
	}

	if id.ServiceAccount == "" {
		return fmt.Errorf("missing service account in SPIFFE ID")
	}

	return nil
}

func ExtractSPIFFEIDFromCert(cert *x509.Certificate) (string, error) {
	if cert == nil {
		return "", fmt.Errorf("certificate is nil")
	}

	for _, ext := range cert.Extensions {
		if ext.Id.String() == "2.5.29.17" {
			for _, name := range cert.URIs {
				if name.Scheme == SPIFFEScheme {
					return name.String(), nil
				}
			}
		}
	}

	for _, uri := range cert.URIs {
		if uri.Scheme == SPIFFEScheme {
			return uri.String(), nil
		}
	}

	return "", fmt.Errorf("no SPIFFE ID found in certificate")
}

func ValidateCertSPIFFEID(cert *x509.Certificate, expectedTrustDomain string) (*SPIFFEID, error) {
	spiffeIDStr, err := ExtractSPIFFEIDFromCert(cert)
	if err != nil {
		return nil, err
	}

	if err := ValidateSPIFFEID(spiffeIDStr, expectedTrustDomain); err != nil {
		return nil, err
	}

	return ParseSPIFFEID(spiffeIDStr)
}

func (id *SPIFFEID) String() string {
	if id.Namespace != "" && id.ServiceAccount != "" {
		return GenerateSPIFFEID(id.TrustDomain, id.Namespace, id.ServiceAccount)
	}
	return GenerateSPIFFEIDWithPath(id.TrustDomain, id.Path)
}

func (id *SPIFFEID) IsWorkloadID() bool {
	return id.Namespace != "" && id.ServiceAccount != ""
}

func MatchSPIFFEID(pattern, spiffeID string) (bool, error) {
	if pattern == spiffeID {
		return true, nil
	}

	if strings.HasSuffix(pattern, "/*") {
		prefix := strings.TrimSuffix(pattern, "/*")
		if strings.HasPrefix(spiffeID, prefix+"/") {
			suffix := strings.TrimPrefix(spiffeID, prefix+"/")
			if !strings.Contains(suffix, "/") {
				return true, nil
			}
		}
	}

	if strings.HasSuffix(pattern, "/**") {
		prefix := strings.TrimSuffix(pattern, "/**")
		if strings.HasPrefix(spiffeID, prefix+"/") {
			return true, nil
		}
	}

	return false, nil
}
