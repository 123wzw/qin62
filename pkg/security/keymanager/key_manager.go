package keymanager

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"fmt"
)

type KeyAlgorithm string

const (
	RSA   KeyAlgorithm = "RSA"
	ECDSA KeyAlgorithm = "ECDSA"
)

type KeyType string

const (
	KeyTypePrivate KeyType = "private"
	KeyTypePublic  KeyType = "public"
	KeyTypeSymmetric KeyType = "symmetric"
)

type RSAPrivateKey = rsa.PrivateKey
type RSAPublicKey = rsa.PublicKey

type KeyStore interface {
	Store(keyID string, data []byte) error
	Load(keyID string) ([]byte, error)
	Delete(keyID string) error
	Exists(keyID string) (bool, error)
	List() ([]string, error)
}

type KeyManager interface {
	GenerateKey(keyID string, algorithm KeyAlgorithm, size int) error
	StoreKey(keyID string, data []byte) error
	LoadKey(keyID string) ([]byte, error)
	DeleteKey(keyID string) error
	KeyExists(keyID string) (bool, error)
	ListKeys() ([]string, error)
}

type KeyManagerImpl struct {
	store KeyStore
}

func NewKeyManager(store KeyStore) *KeyManagerImpl {
	return &KeyManagerImpl{
		store: store,
	}
}

func GenerateRSAKey(bits int) (*rsa.PrivateKey, error) {
	if bits == 0 {
		bits = 2048
	}
	if bits < 2048 {
		return nil, fmt.Errorf("RSA key size must be at least 2048 bits")
	}
	return rsa.GenerateKey(rand.Reader, bits)
}

func GenerateSymmetricKey(size int) ([]byte, error) {
	if size <= 0 {
		size = 32
	}
	key := make([]byte, size)
	_, err := rand.Read(key)
	if err != nil {
		return nil, fmt.Errorf("generate symmetric key failed: %w", err)
	}
	return key, nil
}

func (km *KeyManagerImpl) GenerateKey(keyID string, algorithm KeyAlgorithm, size int) error {
	if keyID == "" {
		return fmt.Errorf("key ID is required")
	}

	var keyData []byte
	var err error

	switch algorithm {
	case RSA:
		key, err := GenerateRSAKey(size)
		if err != nil {
			return err
		}
		keyData, err = MarshalRSAPrivateKey(key)
		if err != nil {
			return err
		}
	case ECDSA:
		return fmt.Errorf("ECDSA key generation not implemented in keymanager, use spiffe package")
	default:
		return fmt.Errorf("unsupported key algorithm: %s", algorithm)
	}

	return km.store.Store(keyID, keyData)
}

func (km *KeyManagerImpl) StoreKey(keyID string, data []byte) error {
	if keyID == "" {
		return fmt.Errorf("key ID is required")
	}
	if len(data) == 0 {
		return fmt.Errorf("key data is empty")
	}
	return km.store.Store(keyID, data)
}

func (km *KeyManagerImpl) LoadKey(keyID string) ([]byte, error) {
	if keyID == "" {
		return nil, fmt.Errorf("key ID is required")
	}
	return km.store.Load(keyID)
}

func (km *KeyManagerImpl) DeleteKey(keyID string) error {
	if keyID == "" {
		return fmt.Errorf("key ID is required")
	}
	return km.store.Delete(keyID)
}

func (km *KeyManagerImpl) KeyExists(keyID string) (bool, error) {
	if keyID == "" {
		return false, fmt.Errorf("key ID is required")
	}
	return km.store.Exists(keyID)
}

func (km *KeyManagerImpl) ListKeys() ([]string, error) {
	return km.store.List()
}

func MarshalRSAPrivateKey(key *rsa.PrivateKey) ([]byte, error) {
	return x509.MarshalPKCS8PrivateKey(key)
}

func UnmarshalRSAPrivateKey(data []byte) (*rsa.PrivateKey, error) {
	key, err := x509.ParsePKCS8PrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("parse RSA private key failed: %w", err)
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("not an RSA private key")
	}
	return rsaKey, nil
}
