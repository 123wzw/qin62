package spiffe

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"net"
	"net/url"

	"github.com/lightmesh/lightmesh/pkg/security/keymanager"
)

type CSRConfig struct {
	TrustDomain    string
	Namespace      string
	ServiceAccount string
	CommonName     string
	Organization   string
	DNSNames       []string
	IPAddresses    []net.IP
	URIs           []*url.URL
	KeyAlgorithm   keymanager.KeyAlgorithm
	KeySize        int
}

type CSRResponse struct {
	CSRPEM []byte
	KeyPEM []byte
	Key    interface{}
}

func GenerateCSR(cfg *CSRConfig) (*CSRResponse, error) {
	if cfg == nil {
		return nil, fmt.Errorf("csr config is nil")
	}

	if cfg.TrustDomain == "" {
		return nil, fmt.Errorf("trust domain is required")
	}

	var priv interface{}
	var err error

	switch cfg.KeyAlgorithm {
	case keymanager.ECDSA, "":
		var curve elliptic.Curve
		switch cfg.KeySize {
		case 256, 0:
			curve = elliptic.P256()
		case 384:
			curve = elliptic.P384()
		case 521:
			curve = elliptic.P521()
		default:
			curve = elliptic.P256()
		}
		priv, err = ecdsa.GenerateKey(curve, rand.Reader)
	case keymanager.RSA:
		priv, err = keymanager.GenerateRSAKey(cfg.KeySize)
	default:
		return nil, fmt.Errorf("unsupported key algorithm: %s", cfg.KeyAlgorithm)
	}

	if err != nil {
		return nil, fmt.Errorf("generate private key failed: %w", err)
	}

	spiffeID := GenerateSPIFFEID(cfg.TrustDomain, cfg.Namespace, cfg.ServiceAccount)
	spiffeURI, err := url.Parse(spiffeID)
	if err != nil {
		return nil, fmt.Errorf("parse SPIFFE ID failed: %w", err)
	}

	uris := []*url.URL{spiffeURI}
	uris = append(uris, cfg.URIs...)

	commonName := cfg.CommonName
	if commonName == "" {
		commonName = fmt.Sprintf("%s.%s.svc", cfg.ServiceAccount, cfg.Namespace)
	}

	org := cfg.Organization
	if org == "" {
		org = "LightMesh"
	}

	template := &x509.CertificateRequest{
		Subject: pkix.Name{
			CommonName:         commonName,
			Organization:       []string{org},
			OrganizationalUnit: []string{cfg.Namespace},
		},
		DNSNames:       cfg.DNSNames,
		IPAddresses:    cfg.IPAddresses,
		URIs:           uris,
		EmailAddresses: nil,
	}

	var signer crypto.Signer
	switch k := priv.(type) {
	case *ecdsa.PrivateKey:
		signer = k
	case *keymanager.RSAPrivateKey:
		signer = k
	default:
		return nil, fmt.Errorf("unsupported key type")
	}

	csrDER, err := x509.CreateCertificateRequest(rand.Reader, template, signer)
	if err != nil {
		return nil, fmt.Errorf("create CSR failed: %w", err)
	}

	csrPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE REQUEST",
		Bytes: csrDER,
	})

	keyPEM, err := EncodeKeyToPEM(priv)
	if err != nil {
		return nil, err
	}

	return &CSRResponse{
		CSRPEM: csrPEM,
		KeyPEM: keyPEM,
		Key:    priv,
	}, nil
}

func ParseCSR(csrPEM []byte) (*x509.CertificateRequest, error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil {
		return nil, fmt.Errorf("failed to decode CSR PEM")
	}

	if block.Type != "CERTIFICATE REQUEST" && block.Type != "NEW CERTIFICATE REQUEST" {
		return nil, fmt.Errorf("invalid PEM type: %s", block.Type)
	}

	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse CSR failed: %w", err)
	}

	return csr, nil
}

func ValidateCSR(csr *x509.CertificateRequest, expectedTrustDomain string) error {
	if csr == nil {
		return fmt.Errorf("CSR is nil")
	}

	if err := csr.CheckSignature(); err != nil {
		return fmt.Errorf("invalid CSR signature: %w", err)
	}

	for _, uri := range csr.URIs {
		if uri.Scheme == "spiffe" {
			if err := ValidateSPIFFEID(uri.String(), expectedTrustDomain); err != nil {
				return fmt.Errorf("invalid SPIFFE ID in CSR: %w", err)
			}
			return nil
		}
	}

	return fmt.Errorf("no SPIFFE ID found in CSR")
}

func ExtractSPIFFEIDFromCSR(csr *x509.CertificateRequest) (string, error) {
	if csr == nil {
		return "", fmt.Errorf("CSR is nil")
	}

	for _, uri := range csr.URIs {
		if uri.Scheme == "spiffe" {
			return uri.String(), nil
		}
	}

	return "", fmt.Errorf("no SPIFFE ID found in CSR")
}
