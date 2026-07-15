package sim

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"
)

// Real certificate tooling for cert-lifecycle faults (SIMULATION_ENGINE §6
// ExpireCert): the injected "expired cert" is a REAL X.509 certificate whose
// NotAfter is genuinely in the past, so real TLS handshakes really fail.

type CertPEM struct {
	CertPEM []byte
	KeyPEM  []byte
}

// GenerateCert creates a self-signed certificate for cn valid in
// [notBefore, notAfter].
func GenerateCert(cn string, notBefore, notAfter time.Time) (CertPEM, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return CertPEM{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 96))
	if err != nil {
		return CertPEM{}, err
	}
	tpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn, Organization: []string{"Acme Retail (synthetic)"}},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{cn},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tpl, &tpl, &key.PublicKey, key)
	if err != nil {
		return CertPEM{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return CertPEM{}, err
	}
	var cert, kb bytes.Buffer
	if err := pem.Encode(&cert, &pem.Block{Type: "CERTIFICATE", Bytes: der}); err != nil {
		return CertPEM{}, err
	}
	if err := pem.Encode(&kb, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}); err != nil {
		return CertPEM{}, err
	}
	return CertPEM{CertPEM: cert.Bytes(), KeyPEM: kb.Bytes()}, nil
}

// ParseCertPEM returns the first certificate in a PEM bundle.
func ParseCertPEM(pemBytes []byte) (*x509.Certificate, error) {
	for rest := pemBytes; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, fmt.Errorf("no CERTIFICATE block in PEM")
		}
		if block.Type == "CERTIFICATE" {
			return x509.ParseCertificate(block.Bytes)
		}
	}
}

// Fingerprint is the hex SHA-256 of the certificate DER — how the scenario
// identifies its planted initial cert (CertExpiry gates on real state).
func Fingerprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(sum[:])
}
