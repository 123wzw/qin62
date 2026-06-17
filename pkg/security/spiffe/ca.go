package spiffe

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"time"

	"github.com/lightmesh/lightmesh/pkg/security/keymanager"
)

type CAConfig struct {
	TrustDomain          string
	Organization         string
	OrganizationalUnit   string
	Country              string
	Locality             string
	Province             string
	RootCertTTL          time.Duration
	IntermediateCertTTL  time.Duration
	KeyAlgorithm         keymanager.KeyAlgorithm
	KeySize              int
}

type CertificateAuthority struct {
	config       *CAConfig
	rootCert     *x509.Certificate
	rootKey      interface{}
	intermediateCert *x509.Certificate
	intermediateKey  interface{}
	certPool     *x509.CertPool
}

type CABundle struct {
	RootCertPEM         []byte
	IntermediateCertPEM []byte
}

func NewCAConfig() *CAConfig {
	return &CAConfig{
		TrustDomain:         "example.org",
		Organization:        "LightMesh",
		OrganizationalUnit:  "Security",
		RootCertTTL:         365 * 24 * time.Hour,
		IntermediateCertTTL: 90 * 24 * time.Hour,
		KeyAlgorithm:        keymanager.ECDSA,
		KeySize:             256,
	}
}

func NewCertificateAuthority(cfg *CAConfig) (*CertificateAuthority, error) {
	if cfg == nil {
		return nil, fmt.Errorf("ca config is nil")
	}

	ca := &CertificateAuthority{
		config:   cfg,
		certPool: x509.NewCertPool(),
	}

	if err := ca.generateRootCA(); err != nil {
		return nil, fmt.Errorf("generate root CA failed: %w", err)
	}

	if err := ca.generateIntermediateCA(); err != nil {
		return nil, fmt.Errorf("generate intermediate CA failed: %w", err)
	}

	return ca, nil
}

func NewCertificateAuthorityFromCerts(cfg *CAConfig, rootCertPEM, rootKeyPEM, intermediateCertPEM, intermediateKeyPEM []byte) (*CertificateAuthority, error) {
	if cfg == nil {
		return nil, fmt.Errorf("ca config is nil")
	}

	ca := &CertificateAuthority{
		config:   cfg,
		certPool: x509.NewCertPool(),
	}

	rootCert, rootKey, err := parseCertAndKey(rootCertPEM, rootKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("parse root cert/key failed: %w", err)
	}
	ca.rootCert = rootCert
	ca.rootKey = rootKey
	ca.certPool.AddCert(rootCert)

	if intermediateCertPEM != nil && intermediateKeyPEM != nil {
		intermediateCert, intermediateKey, err := parseCertAndKey(intermediateCertPEM, intermediateKeyPEM)
		if err != nil {
			return nil, fmt.Errorf("parse intermediate cert/key failed: %w", err)
		}
		ca.intermediateCert = intermediateCert
		ca.intermediateKey = intermediateKey
		ca.certPool.AddCert(intermediateCert)
	}

	return ca, nil
}

func (ca *CertificateAuthority) generateRootCA() error {
	var err error
	ca.rootKey, err = generateKey(ca.config.KeyAlgorithm, ca.config.KeySize)
	if err != nil {
		return fmt.Errorf("generate root key failed: %w", err)
	}

	serialNumber, err := generateSerialNumber()
	if err != nil {
		return err
	}

	rootSPIFFEID := GenerateSPIFFEIDWithPath(ca.config.TrustDomain, "/spire/ca/root")
	rootURI, err := url.Parse(rootSPIFFEID)
	if err != nil {
		return err
	}

	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization:       []string{ca.config.Organization},
			OrganizationalUnit: []string{ca.config.OrganizationalUnit + " Root CA"},
			Country:            []string{ca.config.Country},
			Locality:           []string{ca.config.Locality},
			Province:           []string{ca.config.Province},
		},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(ca.config.RootCertTTL),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		MaxPathLen:            2,
		MaxPathLenZero:        false,
		URIs:                  []*url.URL{rootURI},
	}

	rootCertDER, err := x509.CreateCertificate(rand.Reader, template, template, extractPublicKey(ca.rootKey), ca.rootKey)
	if err != nil {
		return fmt.Errorf("create root certificate failed: %w", err)
	}

	ca.rootCert, err = x509.ParseCertificate(rootCertDER)
	if err != nil {
		return fmt.Errorf("parse root certificate failed: %w", err)
	}

	ca.certPool.AddCert(ca.rootCert)
	return nil
}

func (ca *CertificateAuthority) generateIntermediateCA() error {
	var err error
	ca.intermediateKey, err = generateKey(ca.config.KeyAlgorithm, ca.config.KeySize)
	if err != nil {
		return fmt.Errorf("generate intermediate key failed: %w", err)
	}

	serialNumber, err := generateSerialNumber()
	if err != nil {
		return err
	}

	intermediateSPIFFEID := GenerateSPIFFEIDWithPath(ca.config.TrustDomain, "/spire/ca/intermediate")
	intermediateURI, err := url.Parse(intermediateSPIFFEID)
	if err != nil {
		return err
	}

	template := &x509.Certificate{
		SerialNumber: serialNumber,
		Subject: pkix.Name{
			Organization:       []string{ca.config.Organization},
			OrganizationalUnit: []string{ca.config.OrganizationalUnit + " Intermediate CA"},
			Country:            []string{ca.config.Country},
			Locality:           []string{ca.config.Locality},
			Province:           []string{ca.config.Province},
		},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(ca.config.IntermediateCertTTL),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		MaxPathLen:            1,
		MaxPathLenZero:        false,
		URIs:                  []*url.URL{intermediateURI},
	}

	intermediateCertDER, err := x509.CreateCertificate(
		rand.Reader,
		template,
		ca.rootCert,
		extractPublicKey(ca.intermediateKey),
		ca.rootKey,
	)
	if err != nil {
		return fmt.Errorf("create intermediate certificate failed: %w", err)
	}

	ca.intermediateCert, err = x509.ParseCertificate(intermediateCertDER)
	if err != nil {
		return fmt.Errorf("parse intermediate certificate failed: %w", err)
	}

	ca.certPool.AddCert(ca.intermediateCert)
	return nil
}

func (ca *CertificateAuthority) SignCertificate(csr *x509.CertificateRequest, ttl time.Duration, isCA bool) (*x509.Certificate, error) {
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("invalid CSR signature: %w", err)
	}

	serialNumber, err := generateSerialNumber()
	if err != nil {
		return nil, err
	}

	keyUsage := x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	extKeyUsage := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}

	if isCA {
		keyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature
		extKeyUsage = nil
	}

	template := &x509.Certificate{
		SerialNumber:    serialNumber,
		Subject:         csr.Subject,
		NotBefore:       time.Now().Add(-1 * time.Hour),
		NotAfter:        time.Now().Add(ttl),
		KeyUsage:        keyUsage,
		ExtKeyUsage:     extKeyUsage,
		DNSNames:        csr.DNSNames,
		IPAddresses:     csr.IPAddresses,
		URIs:            csr.URIs,
		EmailAddresses:  csr.EmailAddresses,
		IsCA:            isCA,
		BasicConstraintsValid: true,
		MaxPathLen:     0,
		MaxPathLenZero: !isCA,
	}

	signingCert := ca.intermediateCert
	signingKey := ca.intermediateKey
	if signingCert == nil {
		signingCert = ca.rootCert
		signingKey = ca.rootKey
	}

	certDER, err := x509.CreateCertificate(
		rand.Reader,
		template,
		signingCert,
		csr.PublicKey,
		signingKey,
	)
	if err != nil {
		return nil, fmt.Errorf("sign certificate failed: %w", err)
	}

	return x509.ParseCertificate(certDER)
}

func (ca *CertificateAuthority) VerifyCertificate(cert *x509.Certificate) (bool, error) {
	opts := x509.VerifyOptions{
		Roots:         ca.certPool,
		Intermediates: ca.certPool,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	}

	chains, err := cert.Verify(opts)
	if err != nil {
		return false, fmt.Errorf("certificate verification failed: %w", err)
	}

	return len(chains) > 0, nil
}

func (ca *CertificateAuthority) RootCert() *x509.Certificate {
	return ca.rootCert
}

func (ca *CertificateAuthority) IntermediateCert() *x509.Certificate {
	return ca.intermediateCert
}

func (ca *CertificateAuthority) CertPool() *x509.CertPool {
	return ca.certPool
}

func (ca *CertificateAuthority) TrustDomain() string {
	return ca.config.TrustDomain
}

func (ca *CertificateAuthority) GetCABundle() *CABundle {
	return &CABundle{
		RootCertPEM:         EncodeCertToPEM(ca.rootCert),
		IntermediateCertPEM: EncodeCertToPEM(ca.intermediateCert),
	}
}

func generateKey(algo keymanager.KeyAlgorithm, size int) (interface{}, error) {
	switch algo {
	case keymanager.ECDSA:
		var curve elliptic.Curve
		switch size {
		case 256:
			curve = elliptic.P256()
		case 384:
			curve = elliptic.P384()
		case 521:
			curve = elliptic.P521()
		default:
			curve = elliptic.P256()
		}
		return ecdsa.GenerateKey(curve, rand.Reader)
	case keymanager.RSA:
		return keymanager.GenerateRSAKey(size)
	default:
		return nil, fmt.Errorf("unsupported key algorithm: %v", algo)
	}
}

func generateSerialNumber() (*big.Int, error) {
	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	if err != nil {
		return nil, fmt.Errorf("generate serial number failed: %w", err)
	}
	return serialNumber, nil
}

func extractPublicKey(priv interface{}) interface{} {
	switch k := priv.(type) {
	case *ecdsa.PrivateKey:
		return &k.PublicKey
	case *keymanager.RSAPrivateKey:
		return &k.PublicKey
	default:
		return nil
	}
}

func parseCertAndKey(certPEM, keyPEM []byte) (*x509.Certificate, interface{}, error) {
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return nil, nil, fmt.Errorf("failed to decode certificate PEM")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse certificate failed: %w", err)
	}

	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, nil, fmt.Errorf("failed to decode key PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		key, err = x509.ParseECPrivateKey(keyBlock.Bytes)
		if err != nil {
			key, err = x509.ParsePKCS1PrivateKey(keyBlock.Bytes)
			if err != nil {
				return nil, nil, fmt.Errorf("parse private key failed: %w", err)
			}
		}
	}

	return cert, key, nil
}

func EncodeCertToPEM(cert *x509.Certificate) []byte {
	if cert == nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: cert.Raw,
	})
}

func EncodeKeyToPEM(key interface{}) ([]byte, error) {
	keyBytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("marshal private key failed: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: keyBytes,
	}), nil
}
